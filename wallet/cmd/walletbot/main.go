// Command walletbot is the wallet's Telegram front end. It is stateless: no
// database, only NATS (to walletd and creator) and Redis (conversation state
// and single-use confirm tokens).
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/emoji"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/redisx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/bottoken"
	"github.com/mrjvadi/products/kit/pbotcast"

	"github.com/mrjvadi/products/kit/botbuttons"
	"github.com/mrjvadi/wallet/internal/botui"
	"github.com/mrjvadi/wallet/internal/tonaddr"
)

var version = "dev"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("walletbot stopped", "err", err)
		os.Exit(1)
	}
}

type config struct {
	token, natsURL, redisURL, serviceID, secret, healthAddr, telegramAPI string
	topupAddr                                                            string
	creatorURL, adsURL                                                   string
	creatorName, adsName                                                 string
	noticeEvery                                                          time.Duration
}

func loadConfig(get func(string) string) (config, error) {
	c := config{
		token: get("BOT_TOKEN"), natsURL: get("NATS_URL"), redisURL: get("REDIS_URL"),
		serviceID: get("SERVICE_ID"), secret: get("SERVICE_HMAC_SECRET"),
		healthAddr: get("HEALTH_ADDR"), telegramAPI: get("TELEGRAM_API_URL"),
		topupAddr: strings.TrimSpace(get("TON_DEPOSIT_ADDRESS")),
	}
	if c.serviceID == "" {
		c.serviceID = "walletbot"
	}
	if c.healthAddr == "" {
		c.healthAddr = ":8088"
	}
	for name, v := range map[string]string{"BOT_TOKEN": c.token, "NATS_URL": c.natsURL, "REDIS_URL": c.redisURL, "SERVICE_HMAC_SECRET": c.secret} {
		if strings.TrimSpace(v) == "" {
			return config{}, fmt.Errorf("config: %s is required", name)
		}
	}
	if c.topupAddr != "" {
		if _, err := tonaddr.Parse(c.topupAddr); err != nil {
			return config{}, fmt.Errorf("config: TON_DEPOSIT_ADDRESS is not a valid TON address")
		}
	}
	c.noticeEvery = 15 * time.Second
	if v := get("NOTICE_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Second || d > 10*time.Minute {
			return config{}, fmt.Errorf("config: NOTICE_INTERVAL must be a duration between 1s and 10m")
		}
		c.noticeEvery = d
	}
	c.creatorName = strings.TrimPrefix(strings.TrimSpace(get("CREATOR_BOT_USERNAME")), "@")
	c.adsName = strings.TrimPrefix(strings.TrimSpace(get("ADS_BOT_USERNAME")), "@")
	link := func(env string) (string, error) {
		u := strings.TrimPrefix(strings.TrimSpace(get(env)), "@")
		if u == "" {
			return "", nil
		}
		l, err := botkit.DeepLink(u, "")
		if err != nil {
			return "", fmt.Errorf("config: %s is not a bot username", env)
		}
		return l, nil
	}
	var err error
	if c.creatorURL, err = link("CREATOR_BOT_USERNAME"); err != nil {
		return config{}, err
	}
	if c.adsURL, err = link("ADS_BOT_USERNAME"); err != nil {
		return config{}, err
	}
	return c, nil
}

func run(log *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	conn, err := natsx.Connect(cfg.natsURL, "walletbot/"+version, log, natsx.WithEnvAuth())
	if err != nil {
		return err
	}
	defer conn.Close()
	be, err := botui.NewNATS(conn, cfg.serviceID, servicekey.Derive(cfg.secret, cfg.serviceID))
	if err != nil {
		return err
	}
	rdb, err := redisx.Open(ctx, cfg.redisURL, "walletbot")
	if err != nil {
		return err
	}
	defer rdb.Close()

	var opts []tg.Option
	if cfg.telegramAPI != "" {
		opts = append(opts, tg.WithBase(cfg.telegramAPI))
	}
	tokens, err := bottoken.FromEnv(conn, "walletbot", cfg.telegramAPI, log)
	if err != nil {
		return err
	}
	// The token the operator saved in the panel, else BOT_TOKEN.
	token := tokens.Follow(ctx, pbotv1.Wallet, cfg.token)
	api, err := tg.New(token.Current().Value, opts...)
	if err != nil {
		return err
	}
	switches := pbot.Connect(ctx, conn, pbotv1.Wallet, cfg.secret, rdb, log)
	emojiWriter := emoji.NewWriter(emoji.Default())
	emojiWriter.Log = log
	emojiWriter.Enabled = func(context.Context) bool { return switches.On(pbotv1.KeyCustomEmoji) }
	api.Wrap(emojiWriter.Middleware)
	buttons, err := botbuttons.Platform(botui.Buttons(), switches, log)
	if err != nil {
		return err
	}
	names := tokens.Names(ctx)
	ui := botui.New(be, botui.Config{TopupAddress: cfg.topupAddr, CreatorURL: cfg.creatorURL, AdsURL: cfg.adsURL, Switches: switches,
		CreatorName: names.Of(pbotv1.Creator, cfg.creatorName), AdsName: names.Of(pbotv1.Ads, cfg.adsName), Buttons: buttons})
	bot, err := botkit.New(botkit.Config{Name: "walletbot", Client: api, Router: ui.Router(), Log: log,
		Store: botkit.NewRedisStore(rdb), Limiter: botkit.NewLimiter(2, 8), ErrTable: botui.ErrTable(),
		Messages: botkit.Messages{Expired: botui.ExpiredText},
		Sender:   botkit.Sender{Rich: func() bool { return switches.On(pbotv1.KeyRichPages) }, Arrange: buttons.Arrange}})
	if err != nil {
		return err
	}
	notifier := &botui.Notifier{BE: be, Out: bot.Sender(), Log: log.With("loop", "notices"), Wait: cfg.noticeEvery}
	noticesDone := make(chan struct{})
	go func() { defer close(noticesDone); notifier.Run(ctx) }()
	go func() {
		if err := botkit.ServeHealth(ctx, cfg.healthAddr, rdb.Ping, func(context.Context) error {
			if !conn.IsConnected() {
				return fmt.Errorf("nats disconnected")
			}
			return nil
		}); err != nil {
			log.Error("health server", "err", err)
		}
	}()
	broadcasts, err := pbotcast.Start(ctx, pbotcast.NATS(conn, pbotv1.Wallet, cfg.secret), api,
		func() bool { return switches.On(pbotv1.KeyBroadcast) }, log.With("loop", "broadcast"))
	if err != nil {
		return err
	}
	log.Info("walletbot starting", "version", version, "topup", cfg.topupAddr != "", "time", time.Now().UTC())
	// Each token is a bot that has not been told its menu yet.
	err = token.Poll(ctx, api, func(ctx context.Context) error {
		if err := bot.SetCommands(ctx, botui.Commands()...); err != nil {
			log.Warn("could not register the command menu", "err", err)
		}
		if err := botui.SetProfile(ctx, api); err != nil {
			log.Warn("could not set the bot's description", "err", err)
		}
		return bot.Run(ctx)
	})
	stop()
	<-noticesDone // the notice loop finishes the message it is on, then returns
	broadcasts()
	return err
}
