package main

import (
	"context"
	"log/slog"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/bottoken"

	"github.com/mrjvadi/creator/internal/notify"
)

// sendTokens is the two bots creatord's notices go out with, each following
// the token the operator saved in the panel.
type sendTokens struct {
	creator, wallet *bottoken.Follower
	// creatorName and walletName are the usernames their buttons link to.
	creatorName, walletName func() string
}

func noticeTokens(ctx context.Context, cfg config, conn *natsx.Conn, log *slog.Logger) (sendTokens, error) {
	svc, err := bottoken.FromEnv(conn, "creator", cfg.TelegramAPI, log)
	if err != nil {
		return sendTokens{}, err
	}
	names := svc.Names(ctx)
	return sendTokens{
		creator:     svc.Follow(ctx, pbotv1.Creator, cfg.CreatorBotToken),
		wallet:      svc.Follow(ctx, pbotv1.Wallet, cfg.TopupNoticeBotToken),
		creatorName: names.Of(pbotv1.Creator, cfg.CreatorBotUsername),
		walletName:  names.Of(pbotv1.Wallet, cfg.WalletBotUsername),
	}, nil
}

// keep holds the two clients on the current tokens until ctx ends; either may
// be nil. Top-up notices go out with walletbot's, else creatorbot's.
func (t sendTokens) keep(ctx context.Context, creator, topup *tg.Client) {
	apply := func(bottoken.Token) {
		if creator != nil {
			_ = creator.SetToken(t.creator.Current().Value) // an unusable one leaves the old
		}
		if topup != nil {
			token, _ := notify.TopupToken(t.wallet.Current().Value, t.creator.Current().Value)
			_ = topup.SetToken(token)
		}
	}
	if creator != nil {
		go t.creator.Watch(ctx, apply)
	}
	if topup != nil {
		go t.wallet.Watch(ctx, apply)
	}
}
