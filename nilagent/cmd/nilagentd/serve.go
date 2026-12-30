package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/emoji"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/run"

	"github.com/mrjvadi/nilagent/internal/api"
	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/baseprog"
	"github.com/mrjvadi/nilagent/internal/bot"
	"github.com/mrjvadi/nilagent/internal/browser"
	"github.com/mrjvadi/nilagent/internal/lang"
	"github.com/mrjvadi/nilagent/internal/leak"
	"github.com/mrjvadi/nilagent/internal/llm"
	"github.com/mrjvadi/nilagent/internal/probe"
	"github.com/mrjvadi/nilagent/internal/providers"
	"github.com/mrjvadi/nilagent/internal/search"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/tools"
	"github.com/mrjvadi/nilagent/internal/transfer"
	"github.com/mrjvadi/nilagent/internal/web"
	"github.com/mrjvadi/nilagent/internal/webpage"
	"github.com/mrjvadi/platform-sdk-go/netguard"
)

const zoneName = "Asia/Tehran"

// parts is the running service.
type parts struct {
	bot   *bot.Bot
	api   *api.API
	proxy *netguard.Proxy
	probe *probe.Probe

	buttons *arranged
	// links is nil without a CDN.
	links    *transfer.Links
	keeper   *bank.Keeper
	settings func(context.Context) (settings.Settings, error)
	// client is the bot's, whose token may change while it runs.
	client *tg.Client
}

// upkeep removes expired links, and refreshes the knowledge bank while the
// settings let it.
func (p parts) upkeep(ctx context.Context, log *slog.Logger) {
	if p.links != nil {
		if err := p.links.Sweep(ctx); err != nil {
			log.Info("expired links", "err", err)
		}
	}
	set, err := p.settings(ctx)
	if err != nil || !set.Active || !set.Features.Knowledge || !set.Knowledge.Refresh {
		return
	}
	if err := p.keeper.Tick(ctx, set.Knowledge.DailyRefreshCalls); err != nil {
		log.Info("knowledge upkeep", "err", err)
	}
}

// wire builds the service. guard is how every outgoing web request leaves.
// ops is nil when management is not set up.
func wire(cfg config, st *store.Store, guard *netguard.Guard, ops *bot.Ops, log *slog.Logger) (parts, error) {
	zone, err := time.LoadLocation(zoneName)
	if err != nil {
		return parts{}, err
	}
	words, err := lang.New(log)
	if err != nil {
		return parts{}, err
	}
	client, err := run.NewTelegram(cfg.token, cfg.telegram)
	if err != nil {
		return parts{}, errors.New("config: AGENT_BOT_TOKEN or TELEGRAM_API_BASE is not usable")
	}
	endpoint := llm.New(cfg.llmBase, cfg.llmKey, llm.DefaultAttempt)
	seal, err := sealBox(cfg.sealKey)
	if err != nil {
		return parts{}, errors.New("config: SEAL_KEY is not usable")
	}
	services := providers.New(st, seal)
	// The panel's chat providers come first, the built-in endpoint after them.
	// Everything that asks the model goes through one breaker, so that a spent
	// quota is not hammered.
	model := &llm.Breaker{Next: providers.Model{Set: services, Fallback: endpoint}, Now: time.Now}
	current := func(ctx context.Context) (settings.Settings, error) {
		return st.Settings(ctx, settings.Default(cfg.model))
	}
	wearEmoji(client, current, log)
	box := &tools.Box{Maker: services, Fetch: true, Pages: webpage.NewReader(netguard.NewFetcher(guard, 20*time.Second)), Keep: st, Wishes: st, Now: time.Now, Zone: zone}
	pr := probes(cfg, model, current, box)
	downloads, err := transfer.NewDownloader(guard, cfg.tempDir)
	if err != nil {
		return parts{}, err
	}
	links := connectHub(cfg, st, zone, box, pr)
	knowledge := &bank.Bank{Store: st, Model: model, Now: time.Now, Research: bank.Web{Search: box.Search, Read: box.Pages},
		Name: func(ctx context.Context) string { return pr.ModelID(ctx) }}
	if box.Search != nil {
		box.Claims = knowledge
	}
	box.Leaks = leak.New(cfg.secrets()...)
	buttons, err := newArranged(st, words, current, log)
	if err != nil {
		return parts{}, fmt.Errorf("buttons: %w", err)
	}
	agentBot := bot.New(bot.Config{TG: client, Store: st, Model: model, Tools: box, Settings: current, Leaks: box.Leaks, Bank: knowledge,
		Files: downloads, Links: links, Providers: services, Admins: cfg.admins, Quota: model, Words: words, Now: time.Now, Zone: zone, Log: log, Ops: ops, Buttons: buttons})
	model.Opened = agentBot.QuotaOpened
	return parts{
		client: client, links: links, buttons: buttons, keeper: &bank.Keeper{Bank: knowledge, Store: st, Zone: zone}, settings: current,
		bot: agentBot, probe: pr, proxy: netguard.NewProxy(guard, log),
		api: &api.API{Store: st, Providers: services, Links: links, Settings: current, Model: model, Models: endpoint, Quota: model, Tools: box, Bank: knowledge, Probe: pr,
			Identity: agentBot.Identity, ReadsAll: agentBot.ReadsAll, Leaks: box.Leaks, Key: cfg.key, Admins: cfg.admins, Zone: zone, Now: time.Now, Log: log, MuseToken: cfg.museToken, MuseEditor: cfg.museEditor,
			Buttons: buttons.routes, Pages: web.Files()},
	}, nil
}

// probes is the check of the model, and gives the tools the search and the
// browser that are set up.
func probes(cfg config, model *llm.Breaker, current func(context.Context) (settings.Settings, error), box *tools.Box) *probe.Probe {
	pr := &probe.Probe{Model: model, Now: time.Now, ModelID: func(ctx context.Context) string {
		if s, err := current(ctx); err == nil {
			return s.Model
		}
		return cfg.model
	}}
	// A nil pointer in an interface would look configured.
	if cfg.searxURL != "" {
		s := search.New(cfg.searxURL)
		box.Search, pr.Search = s, s
	}
	if cfg.browserURL != "" {
		b := browser.New(cfg.browserURL)
		box.Browser, pr.Browser = b, b
	}
	return pr
}

// wearEmoji draws the platform's custom emoji pack into what the bot sends,
// unless the switch is off for the platform or for the chat being answered.
func wearEmoji(client *tg.Client, current func(context.Context) (settings.Settings, error), log *slog.Logger) {
	writer := emoji.NewWriter(emoji.Default())
	writer.Log = log
	writer.Enabled = func(ctx context.Context) bool {
		if bot.PlainEmoji(ctx) {
			return false
		}
		set, err := current(ctx)
		return err == nil && set.Features.PremiumEmoji
	}
	client.Wrap(writer.Middleware)
}

// connectHub gives the tools the data hub's services, and returns the public
// links when the CDN is set up.
func connectHub(cfg config, st *store.Store, zone *time.Location, box *tools.Box, pr *probe.Probe) *transfer.Links {
	hub := baseprog.New(cfg.baseprogURL, cfg.baseprogKey, zone)
	if hub == nil {
		return nil
	}
	box.Prices, pr.Prices, box.News, box.Hub = hub, hub, hub, hub
	cdn := baseprog.NewCDN(hub, cfg.cdnUpload, cfg.cdnURL)
	if cdn == nil {
		return nil
	}
	links := &transfer.Links{Store: st, CDN: cdn, Now: time.Now}
	box.Links = links
	return links
}

func serve(ctx context.Context, cfg config, log *slog.Logger) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	st, err := store.Open(ctx, cfg.dsn)
	if err != nil {
		return err
	}
	defer st.Close()
	ops, closeOps := operations(cfg, log)
	defer closeOps()
	p, err := wire(cfg, st, &netguard.Guard{}, ops, log)
	if err != nil {
		return err
	}
	failed := make(chan error, 3)
	servers := []*http.Server{
		{Addr: cfg.adminAddr, Handler: p.api.MuseHandler(p.api.Handler()), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
			WriteTimeout: 4 * time.Minute, IdleTimeout: 2 * time.Minute},
		// No read or write timeout: the proxy sets its own deadline on a tunnel.
		{Addr: cfg.proxyAddr, Handler: p.proxy, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute},
	}
	for _, srv := range servers {
		go func() {
			if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				failed <- err
			}
		}()
	}
	go func() {
		if err := botkit.ServeHealth(ctx, cfg.health, st.Ping); err != nil {
			failed <- err
		}
	}()
	p.buttons.refresh(ctx)
	var loops run.Loops
	loops.Go(func() { run.Every(ctx, buttonsEvery, p.buttons.refresh) })
	loops.Go(func() { runBot(ctx, cfg, p, log) })
	loops.Go(func() { run.Every(ctx, probe.Every, func(ctx context.Context) { p.probe.Run(ctx) }) })
	loops.Go(func() { run.Every(ctx, time.Minute, func(ctx context.Context) { p.upkeep(ctx, log) }) })
	log.Info("nilagentd serving", "admin", cfg.adminAddr, "proxy", cfg.proxyAddr,
		"search", cfg.searxURL != "", "browser", cfg.browserURL != "",
		"prices", cfg.baseprogURL != "" && cfg.baseprogKey != "")
	select {
	case <-ctx.Done():
	case err = <-failed:
	}
	stop()
	shutdown(ctx, servers)
	loops.Wait(10 * time.Second)
	return err
}

func shutdown(ctx context.Context, servers []*http.Server) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	for _, srv := range servers {
		_ = srv.Shutdown(ctx)
	}
}
