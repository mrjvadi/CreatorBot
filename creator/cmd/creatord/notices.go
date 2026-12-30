package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/creator/internal/notify"
	"github.com/mrjvadi/creator/internal/payclient"
	"github.com/mrjvadi/creator/internal/store"
)

// startExpiryNotices starts the sweeper that warns customers before a bot
// stops. It sends with creatorbot's token and never polls.
func startExpiryNotices(ctx context.Context, cfg config, conn *natsx.Conn, st *store.Store, wallet *payclient.Client, now func() time.Time, log *slog.Logger) error {
	tokens, err := noticeTokens(ctx, cfg, conn, log)
	if err != nil {
		return err
	}
	topupTok, fromCreator := notify.TopupToken(tokens.wallet.Current().Value, tokens.creator.Current().Value)
	if cfg.CreatorBotToken == "" && topupTok == "" {
		log.Info("CREATOR_BOT_TOKEN is not set: expiry and top-up notices are off")
		return nil
	}
	var api *tg.Client
	if cfg.CreatorBotToken != "" {
		if api, err = tg.New(tokens.creator.Current().Value, tgOpts(cfg)...); err != nil {
			return err // the message names no token
		}
	}
	var topupAPI *tg.Client
	if topupTok != "" {
		if topupAPI, err = tg.New(topupTok, tgOpts(cfg)...); err != nil {
			return err
		}
	}
	tokens.keep(ctx, api, topupAPI)
	if cfg.TopupNoticeEvery > 0 && topupTok != "" {
		if fromCreator {
			log.Info("TOPUP_NOTICE_BOT_TOKEN is not set: top-up notices go out from creatorbot")
		}
		ts, err := notify.NewTopupSweeper(notify.TopupPG{Pool: st.Pool()}, notify.TelegramSender(topupAPI), now,
			notify.TopupConfig{WalletBotUsername: cfg.WalletBotUsername, WalletBotName: tokens.walletName}, log)
		if err != nil {
			return err
		}
		go loop(ctx, cfg.TopupNoticeEvery, func(ctx context.Context) {
			r, err := ts.Sweep(ctx)
			if err != nil {
				log.Error("top-up notices", "err", err)
				return
			}
			if r.Sent+r.GaveUp+r.Retry > 0 {
				log.Info("top-up notices", "sent", r.Sent, "gave_up", r.GaveUp, "retry", r.Retry)
			}
		})
	} else if cfg.TopupNoticeEvery == 0 {
		log.Info("TOPUP_NOTICE_INTERVAL is 0: top-up notices are off")
	}
	if api == nil {
		log.Info("CREATOR_BOT_TOKEN is not set: expiry and upgrade notices are off")
		return nil
	}
	if cfg.UpgradeNoticeEvery > 0 {
		us, err := notify.NewUpgradeSweeper(notify.UpgradePG{Pool: st.Pool()}, notify.TelegramSender(api), now, notify.UpgradeConfig{}, log)
		if err != nil {
			return err
		}
		vs, err := notify.NewVersionSweeper(notify.VersionPG{Pool: st.Pool()}, notify.TelegramSender(api), now,
			notify.VersionConfig{BotUsername: cfg.CreatorBotUsername, BotName: tokens.creatorName}, log)
		if err != nil {
			return err
		}
		ws, err := notify.NewVersionSweeper(notify.WithdrawnPG{Pool: st.Pool()}, notify.TelegramSender(api), now,
			notify.VersionConfig{BotUsername: cfg.CreatorBotUsername, BotName: tokens.creatorName}, log)
		if err != nil {
			return err
		}
		addresses, err := notify.NewAddressSweeper(notify.AddressPG{Pool: st.Pool()}, notify.TelegramSender(api), log)
		if err != nil {
			return err
		}
		alerts, err := notify.NewFixAlertSweeper(notify.FixAlertPG{Pool: st.Pool()}, notify.TelegramSender(api), cfg.OperatorUsers, now, log)
		if err != nil {
			return err
		}
		go loop(ctx, cfg.UpgradeNoticeEvery, func(ctx context.Context) {
			if r, err := addresses.Sweep(ctx); err != nil {
				log.Error("address notices", "err", err)
			} else if r.Sent+r.GaveUp+r.Retry > 0 {
				log.Info("address notices", "sent", r.Sent, "gave_up", r.GaveUp, "retry", r.Retry)
			}
			if r, err := alerts.Sweep(ctx); err != nil {
				log.Error("fix alerts", "err", err)
			} else if r.Sent+r.GaveUp+r.Retry > 0 {
				log.Info("fix alerts", "sent", r.Sent, "gave_up", r.GaveUp, "retry", r.Retry)
			}
			r, err := us.Sweep(ctx)
			if err != nil {
				log.Error("upgrade notices", "err", err)
			} else if r.Sent+r.GaveUp+r.Retry > 0 {
				log.Info("upgrade notices", "sent", r.Sent, "gave_up", r.GaveUp, "retry", r.Retry)
			}
			r, err = vs.Sweep(ctx)
			if err != nil {
				log.Error("version notices", "err", err)
			} else if r.Sent+r.GaveUp+r.Retry > 0 {
				log.Info("version notices", "sent", r.Sent, "gave_up", r.GaveUp, "retry", r.Retry)
			}
			r, err = ws.Sweep(ctx)
			if err != nil {
				log.Error("withdrawn notices", "err", err)
			} else if r.Sent+r.GaveUp+r.Retry > 0 {
				log.Info("withdrawn notices", "sent", r.Sent, "gave_up", r.GaveUp, "retry", r.Retry)
			}
		})
	} else {
		log.Info("UPGRADE_NOTICE_INTERVAL is 0: upgrade notices are off")
	}
	if cfg.ExpiryNoticeEvery == 0 {
		log.Info("EXPIRY_NOTICE_INTERVAL is 0: expiry notices are off")
		return nil
	}
	sw, err := notify.New(notify.PG{Pool: st.Pool()}, notify.TelegramSender(api), wallet, now,
		notify.Config{BotUsername: cfg.CreatorBotUsername, BotName: tokens.creatorName, AutoRenewActive: cfg.AutoRenewActive}, log)
	if err != nil {
		return err
	}
	if cfg.CreatorBotUsername == "" {
		log.Info("CREATOR_BOT_USERNAME is not set: expiry notices carry no button")
	}
	go loop(ctx, cfg.ExpiryNoticeEvery, func(ctx context.Context) {
		r, err := sw.Sweep(ctx)
		if err != nil {
			log.Error("expiry notices", "err", err)
			return
		}
		if r.Sent+r.GaveUp+r.Retry > 0 {
			log.Info("expiry notices", "sent", r.Sent, "gave_up", r.GaveUp, "retry", r.Retry)
		}
	})
	return nil
}

func tgOpts(cfg config) []tg.Option {
	if cfg.TelegramAPI == "" {
		return nil
	}
	return []tg.Option{tg.WithBase(cfg.TelegramAPI)}
}
