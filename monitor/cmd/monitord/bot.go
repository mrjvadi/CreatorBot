package main

import (
	"context"
	"log/slog"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"
	"github.com/mrjvadi/products/kit/updateloop"

	"github.com/mrjvadi/monitor/internal/creator"
	"github.com/mrjvadi/monitor/internal/deliver"
	"github.com/mrjvadi/monitor/internal/groupbot"
	words "github.com/mrjvadi/monitor/internal/lang"
	"github.com/mrjvadi/monitor/internal/store"
)

// telegramBot is what the alerts and the group bot share: one client, one
// language.
type telegramBot struct {
	client *tg.Client
	words  lang.Printer
}

// newTelegramBot is nil without a token.
func newTelegramBot(cfg config, log *slog.Logger) (*telegramBot, error) {
	if cfg.BotToken == "" && cfg.client == nil {
		log.Info("no MONITOR_BOT_TOKEN: alerts are recorded, nothing is sent")
		return nil, nil
	}
	bundle, err := words.New(log)
	if err != nil {
		return nil, err
	}
	client := cfg.client
	if client == nil {
		var opts []tg.Option
		if cfg.APIBase != "" {
			opts = append(opts, tg.WithBase(cfg.APIBase))
		}
		if client, err = tg.New(cfg.BotToken, opts...); err != nil {
			return nil, err
		}
	}
	return &telegramBot{client: client, words: bundle.Printer(cfg.Lang)}, nil
}

// directory asks creator whose bots are whose.
func directory(cfg config, conn *natsx.Conn) creator.Client {
	return creator.NewClient(creator.Client{Conn: conn, Caller: agentv1.Caller{
		ServiceID: serviceID, ServiceKey: servicekey.Derive(cfg.Secret, serviceID),
	}})
}

func (t *telegramBot) deliverer(cfg config, st *store.Store, names creator.Client, log *slog.Logger) *deliver.Deliverer {
	return &deliver.Deliverer{
		Store: st, Messenger: deliver.Telegram{Sender: &botkit.Sender{API: t.client}},
		Lang: t.words, Owner: cfg.Owner, Log: log,
		Names: names.Names,
		Buttons: func(a monitorv1.Alert) *tg.InlineKeyboardMarkup {
			return groupbot.AlertButtons(t.words, a, cfg.PanelURL)
		},
	}
}

// run answers the group until ctx ends. A token Telegram does not accept yet
// is tried again: alerts and the panel work meanwhile.
func (t *telegramBot) run(ctx context.Context, cfg config, st *store.Store, conn *natsx.Conn, log *slog.Logger) {
	me, err := t.client.GetMe(ctx)
	for err != nil {
		log.Warn("the group bot cannot start", "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
		me, err = t.client.GetMe(ctx)
	}
	group := &groupbot.Bot{
		Store: st, Lang: t.words, Owner: cfg.Owner, Username: me.Username, Now: time.Now, Log: log,
		Chat:      groupbot.Telegram{Sender: &botkit.Sender{API: t.client}},
		Directory: directory(cfg, conn),
	}
	updateloop.Loop{
		Log: log,
		Poll: func(ctx context.Context, offset int64) ([]tg.Update, error) {
			return t.client.GetUpdates(ctx, offset, updateloop.Timeout)
		},
		Handle: func(ctx context.Context, u tg.Update) {
			updateloop.Guard(ctx, nil, log, u, func() { group.Handle(ctx, u) })
		},
	}.Run(ctx)
}
