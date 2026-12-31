// adsd is the ads service: it answers products with signed sponsor seats,
// learns who joined where through which bot, pays renters daily, and
// serves the operator's and console's management surface.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	servicev1 "github.com/mrjvadi/platform-contracts/service/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/bottoken"

	"github.com/mrjvadi/ads/internal/auth"
	"github.com/mrjvadi/ads/internal/clients"
	"github.com/mrjvadi/ads/internal/notify"
	"github.com/mrjvadi/ads/internal/service"
	"github.com/mrjvadi/ads/internal/store"
)

var version = "dev"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(log); err != nil {
		log.Error("adsd stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.PostgresDSN)
	if err != nil {
		return err
	}
	defer st.Close()

	authorizer := auth.New(cfg.ServiceHMACSecret, cfg.Operators...)
	if !authorizer.Configured() {
		log.Error("SERVICE_HMAC_SECRET is not set: every management request will be refused")
	}
	conn, err := natsx.Connect(cfg.NATSURL, "adsd/"+version, log, natsx.WithEnvAuth())
	if err != nil {
		return err
	}
	defer conn.Close()
	cl, err := clients.New(conn, cfg.ServiceID, auth.ComputeServiceKey(cfg.ServiceHMACSecret, cfg.ServiceID))
	if err != nil {
		return err
	}
	now := func() time.Time { return time.Now().UTC() }
	// The token and usernames the operator saved in the panel, else the
	// environment's.
	tokens, err := bottoken.FromEnv(conn, "ads", cfg.TelegramAPI, log)
	if err != nil {
		return err
	}
	adsBotName := tokens.Names(ctx).Of(pbotv1.Ads, cfg.AdsBotUsername)
	svc, err := service.New(st, cl, cl, cl, authorizer, now,
		service.Config{Key: cfg.Key, AdsAccount: cfg.AdsAccount, Revenue: cfg.Revenue, RecheckAfter: cfg.RecheckAfter, PublicURL: cfg.PublicURL,
			ChannelBotURL: cfg.ChannelBotURL, GroupBotURL: cfg.GroupBotURL, AdsBotUsername: cfg.AdsBotUsername, AdsBotName: adsBotName}, log)
	if err != nil {
		return err
	}

	// The product side.
	if err := conn.QueueRespond(sponsorv1.SubjSlots, sponsorv1.SubjQueue, handle(svc.Slots)); err != nil {
		return err
	}
	if err := conn.QueueRespond(sponsorv1.SubjMembership, sponsorv1.SubjQueue, func(ctx context.Context, body []byte) (any, error) {
		e, err := natsx.Decode[sponsorv1.MembershipEvent](body)
		if err != nil {
			log.Warn("malformed membership event", "err", err)
			return nil, nil
		}
		if err := svc.Membership(ctx, e); err != nil {
			log.Warn("membership not recorded", "instance", e.Instance, "err", err)
		}
		return nil, nil
	}); err != nil {
		return err
	}
	// View ads: products report each ad they actually sent; best effort, and
	// the store's uniqueness decides who is counted.
	if err := conn.QueueRespond(sponsorv1.SubjView, sponsorv1.SubjQueue, func(ctx context.Context, body []byte) (any, error) {
		e, err := natsx.Decode[sponsorv1.ViewEvent](body)
		if err != nil {
			log.Warn("malformed view event", "err", err)
			return nil, nil
		}
		if _, err := svc.View(ctx, e); err != nil {
			log.Warn("view not recorded", "instance", e.Instance, "err", err)
		}
		return nil, nil
	}); err != nil {
		return err
	}
	// The click intent and the join-request decision of a campaign's one
	// shared link (LAW-ADS-LINK-01): products report clicks, the
	// member-bot asks before approving a request.
	if err := conn.QueueRespond(sponsorv1.SubjJoinIntent, sponsorv1.SubjQueue, func(ctx context.Context, body []byte) (any, error) {
		e, err := natsx.Decode[sponsorv1.JoinIntent](body)
		if err != nil {
			log.Warn("malformed join intent", "err", err)
			return nil, nil
		}
		if err := svc.JoinIntent(ctx, e); err != nil {
			log.Warn("join intent not recorded", "instance", e.Instance, "campaign", e.CampaignID, "err", err)
		}
		return nil, nil
	}); err != nil {
		return err
	}
	if err := conn.QueueRespond(memberv1.SubjJoinDecide, adsv1.SubjQueue, handle(svc.JoinDecide)); err != nil {
		return err
	}
	// Member-bot readiness: the standing client asks the member service, and
	// its "standing changed" event, kept by the member-bot until confirmed,
	// dates the loss and makes every campaign on that chat look again at once.
	// The sweep below is the safety net.
	svc.SetStanding(cl)
	svc.SetPublisher(cl)
	if err := conn.QueueRespond(memberv1.SubjStandingChanged, adsv1.SubjQueue, confirmed(log, svc.StandingEvent)); err != nil {
		return err
	}
	if err := subscribePublisherEvents(conn, svc, log); err != nil {
		return err
	}
	// The management side.
	routes := append([]route{
		{adsv1.SubjCategories, handle(svc.Categories)},
		{adsv1.SubjSaveCategory, handle(svc.SaveCategory)},
		{adsv1.SubjCampaigns, handle(svc.Campaigns)},
		{adsv1.SubjSaveCampaign, handle(svc.SaveCampaign)},
		{adsv1.SubjSettings, handle(svc.Settings)},
		{adsv1.SubjSaveSettings, handle(svc.SaveSettings)},
		{adsv1.SubjSettlements, handle(svc.Settlements)},
		{adsv1.SubjStats, handle(svc.Stats)},
		{adsv1.SubjSettleNow, handle(svc.SettleNow)},
		{adsv1.SubjReleaseSettlement, handle(svc.ReleaseSettlement)},
		{adsv1.SubjVoidSettlement, handle(svc.VoidSettlement)},
		{adsv1.SubjInstance, handle(svc.Instance)},
		{adsv1.SubjSetCategory, handle(svc.SetCategory)},
		// The advertiser side, for the hub.
		{adsv1.SubjMyCampaigns, handle(svc.MyCampaigns)},
		{adsv1.SubjCreateCampaign, handle(svc.CreateCampaign)},
		{adsv1.SubjFundCampaign, handle(svc.FundCampaign)},
		{adsv1.SubjPauseCampaign, handle(svc.PauseCampaign)},
		{adsv1.SubjDeleteCampaign, handle(svc.DeleteCampaign)},
		{adsv1.SubjDecideCampaign, handle(svc.DecideCampaign)},
		{adsv1.SubjCampaignLink, handle(svc.SetCampaignLink)},
		{adsv1.SubjReadiness, handle(svc.Readiness)},
		{adsv1.SubjMemberPool, handle(svc.MemberPool)},
		{adsv1.SubjCreativeGet, handle(svc.CreativeGet)},
		{adsv1.SubjReports, handle(svc.Reports)},
		{adsv1.SubjReport, handle(svc.Report)},
		{adsv1.SubjReportUsers, handle(svc.ReportUsers)},
		{adsv1.SubjReportShare, handle(svc.ShareReport)},
		{adsv1.SubjReportLimits, handle(svc.ReportLimits)},
		{adsv1.SubjSaveReportLimits, handle(svc.SaveReportLimits)},
		{adsv1.SubjReportSections, handle(svc.ReportSections)},
		{adsv1.SubjSaveReportSections, handle(svc.SaveReportSections)},
	}, publisherRoutes(svc)...)
	for _, r := range routes {
		if err := conn.QueueRespond(r.subject, adsv1.SubjQueue, r.handler); err != nil {
			return err
		}
	}

	// Decision notices to advertisers: send-only, with adsbot's token (adsbot
	// polls; sending from here does not conflict). Optional.
	if cfg.BotToken != "" {
		var tgOpts []tg.Option
		if cfg.TelegramAPI != "" {
			tgOpts = append(tgOpts, tg.WithBase(cfg.TelegramAPI))
		}
		token := tokens.Follow(ctx, pbotv1.Ads, cfg.BotToken)
		tgc, err := tg.New(token.Current().Value, tgOpts...)
		if err != nil {
			return err
		}
		go token.Keep(ctx, tgc, nil)
		notifier := notify.New(&botkit.Sender{API: tgc}, cfg.AdsBotUsername, log)
		notifier.Live = adsBotName
		svc.OnDecision(notifier.Decided)
		svc.OnEnded(notifier.Ended)
		svc.OnReadiness(notifier.Readiness)
		svc.OnGap(func(ctx context.Context, g service.Gap) { notifier.Gap(ctx, cfg.AdminIDs, g) })
		svc.OnLinkLimit(func(ctx context.Context, chat int64, n int) { notifier.LinkLimit(ctx, cfg.AdminIDs, chat, n) })
	} else {
		log.Info("BOT_TOKEN is not set: advertisers are not told about decisions in Telegram")
	}

	// Settlement: every SettleEvery; a bot settles at most once a day, so
	// running hourly means a renter is paid within an hour of the day's
	// first pass and a crash-left payout is finished within an hour.
	go func() {
		t := time.NewTicker(cfg.SettleEvery)
		defer t.Stop()
		for {
			if rep, err := svc.Settle(ctx); err != nil {
				log.Error("settle", "err", err)
			} else if rep.Settlements > 0 || rep.Held > 0 {
				log.Info("settled", "settlements", rep.Settlements, "held", rep.Held, "paid_minor", rep.PaidMinor, "fee_minor", rep.FeeMinor)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()

	// Readiness: look at every live campaign's chat every few minutes, and
	// once at start so the rows migrated as 'unchecked' are settled at once.
	go func() {
		t := time.NewTicker(cfg.ReadinessEvery)
		defer t.Stop()
		for {
			svc.Sweep(ctx)
			svc.CloseEnded(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()

	startPublisherLoops(ctx, svc, cfg, log)

	identity := servicev1.Identity{Name: "ads", Version: version, Instance: cfg.Instance}
	if err := identity.Validate(); err != nil {
		return err
	}
	srv := &http.Server{Addr: cfg.HealthAddr, Handler: newHealth(identity, st, conn), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("health server", "err", err)
		}
	}()
	log.Info("adsd listening", "version", version, "instance", cfg.Instance, "nats", cfg.NATSURL, "health", cfg.HealthAddr)
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
	return nil
}

// handle turns a typed handler into a transport handler with the errors/v1
// envelope (creatord's shape).
func handle[Req any, Res any](fn func(context.Context, Req) (Res, error)) natsx.Handler {
	return func(ctx context.Context, body []byte) (any, error) {
		req, err := natsx.Decode[Req](body)
		if err != nil {
			return errorsv1.Fail[Res](errorsv1.New(errorsv1.CodeInvalidArgument, "malformed request")), nil
		}
		res, err := fn(ctx, req)
		if err != nil {
			return errorsv1.Fail[Res](toWireError(err)), nil
		}
		return errorsv1.Ok(res), nil
	}
}

func toWireError(err error) *errorsv1.Error {
	var f service.Fault
	if !errors.As(err, &f) {
		return errorsv1.New(errorsv1.CodeInternal, "internal error")
	}
	code := map[string]errorsv1.Code{
		service.CodeUnauthenticated:    errorsv1.CodeUnauthenticated,
		service.CodePermissionDenied:   errorsv1.CodePermissionDenied,
		service.CodeInvalidArgument:    errorsv1.CodeInvalidArgument,
		service.CodeFailedPrecondition: errorsv1.CodeFailedPrecondition,
		service.CodeNotFound:           errorsv1.CodeNotFound,
		service.CodeConflict:           errorsv1.CodeConflict,
	}[f.Code]
	if code == "" {
		return errorsv1.New(errorsv1.CodeInternal, "internal error")
	}
	out := errorsv1.New(code, f.Message)
	if f.Reason != "" {
		out = out.WithReason(f.Reason)
	}
	return out
}
