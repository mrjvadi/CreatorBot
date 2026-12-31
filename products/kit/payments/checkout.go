package payments

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// Why a method is not offered (catalogue keys).
const (
	ReasonOff       = "pay.not_ready.off"
	ReasonSwitch    = "pay.not_ready.switch"
	ReasonNoCard    = "pay.not_ready.no_card"
	ReasonCardsFull = "pay.not_ready.cards_full"
	ReasonNoKey     = "pay.not_ready.no_key"
	ReasonNoAddress = "pay.not_ready.no_address"
	ReasonNoRate    = "pay.not_ready.no_rate"
	ReasonNoBox     = "pay.not_ready.no_box"
	ReasonUnknown   = "pay.not_ready.unknown"
)

// Ready says whether a method could be offered to somebody now, and why not.
func (e *Engine) Ready(ctx context.Context, m Method) (bool, string, error) {
	reason, err := e.notReady(ctx, e.c.DB, m)
	if err == nil && reason == "" && !m.Enabled {
		reason = ReasonOff
	}
	return reason == "" && err == nil, reason, err
}

func (e *Engine) notReady(ctx context.Context, q querier, m Method) (string, error) {
	info, ok := e.kind(m.Kind)
	if !ok {
		return ReasonUnknown, nil
	}
	if reason := e.missingKey(info, m); reason != "" {
		return reason, nil
	}
	if m.Kind == KindCard {
		return e.cardsNotReady(ctx, q, m)
	}
	if info.Online {
		return e.onlineNotReady(ctx, info, m), nil
	}
	return "", nil
}

func (e *Engine) missingKey(info KindInfo, m Method) string {
	for _, f := range info.Fields {
		if !f.Required {
			continue
		}
		if f.Secret && !slices.Contains(m.SecretSet, f.Name) || !f.Secret && m.Values[f.Name] == "" {
			if f.Secret && !e.c.Box.Available() {
				return ReasonNoBox
			}
			return ReasonNoKey
		}
	}
	return ""
}

func (e *Engine) cardsNotReady(ctx context.Context, q querier, m Method) (string, error) {
	cards, err := e.cards(ctx, q, m.ID, 0)
	switch {
	case err != nil:
		return "", err
	case !slices.ContainsFunc(cards, func(c Card) bool { return c.Enabled }):
		return ReasonNoCard, nil
	case !slices.ContainsFunc(cards, func(c Card) bool { return c.room(1) }):
		return ReasonCardsFull, nil
	}
	return "", nil
}

func (e *Engine) onlineNotReady(ctx context.Context, info KindInfo, m Method) string {
	switch {
	case !e.on(ctx, FeatureOnline):
		return ReasonSwitch
	case info.PublicAddress && e.c.PublicURL == "":
		return ReasonNoAddress
	case info.Currency == "USD" && e.usdRate(ctx, m) <= 0:
		return ReasonNoRate
	}
	return ""
}

// usdRate is the owner's fixed number, else the platform's fresh price.
func (e *Engine) usdRate(ctx context.Context, m Method) int64 {
	if n, err := strconv.ParseInt(m.Values[FieldUSDRate], 10, 64); err == nil && n > 0 {
		return n
	}
	if e.c.USDRate == nil {
		return 0
	}
	n, ok := e.c.USDRate(ctx)
	if !ok {
		return 0
	}
	return n
}

// Choice is one method offered for an order.
type Choice struct {
	Kind          string
	Label         string // the owner's; "" uses pay.<kind>.label
	Note          string
	Asked         int64 // what would be asked
	AskedCurrency string
}

// asked is what a method asks for a due, and whether it takes its currency.
func (e *Engine) asked(ctx context.Context, m Method, d Due) (int64, string, bool) {
	switch m.Kind {
	case KindWallet:
		return d.Amount, d.Currency, !d.Topup
	case KindCard:
		return d.Amount, d.Currency, d.Currency != "TON" && d.Currency != "TRON" && d.Currency != "XTR"
	case KindTON:
		if d.Currency == "TON" {
			return d.Amount, d.Currency, true
		}
		// A Toman due (e.g. a top-up stated in Toman) is asked in
		// nanoTON at the shared fresh rate only; no fresh rate, not
		// offered (fail closed, never a guessed rate). Catalog prices
		// are fixed TON (owner correction 2026-12-31): their dues are
		// created in TON with the fixed nanoTON amount and never pass
		// through this conversion; Toman is display only there.
		if d.Currency != "IRT" || e.c.TONRate == nil {
			return 0, "", false
		}
		rate, ok := e.c.TONRate(ctx)
		nano, ok := TomanToNanoTON(d.Amount, rate)
		return nano, "TON", ok
	case KindTRON:
		return d.Amount, d.Currency, d.Currency == "TRON"
	case KindStars:
		if d.Currency == "XTR" {
			return d.Amount, "XTR", true
		}
		rate, err := strconv.ParseInt(m.Values[FieldRate], 10, 64)
		if err != nil || rate <= 0 || d.Currency == "TON" || d.Currency == "TRON" {
			return 0, "", false
		}
		return d.Amount/rate + min(d.Amount%rate, 1), "XTR", true
	}
	return d.Amount, d.Currency, d.Currency == "IRT"
}

// inLimits applies the method's and the kind's amounts and the account age. A
// free order is only confirmed: no amount limit applies to it.
func (e *Engine) inLimits(m Method, d Due) bool {
	info, _ := e.kind(m.Kind)
	if d.Amount > 0 && (d.Amount < m.Min || (m.Max > 0 && d.Amount > m.Max) ||
		d.Amount < info.Min || (info.Max > 0 && d.Amount > info.Max)) {
		return false
	}
	return m.MinAccountDays <= 0 || d.Since.IsZero() || e.now().Sub(d.Since) >= time.Duration(m.MinAccountDays)*24*time.Hour
}

// offer says whether m is offered to user for d, and what it asks.
func (e *Engine) offer(ctx context.Context, tx pgx.Tx, m Method, d Due, user int64) (int64, string, error) {
	if !m.Enabled || d.Amount < 0 || (d.Amount == 0 && m.Kind != KindWallet) {
		return 0, "", ErrNotOffered
	}
	amount, currency, ok := e.asked(ctx, m, d)
	if !ok || (d.Amount > 0 && amount <= 0) || !e.inLimits(m, d) {
		return 0, "", ErrNotOffered
	}
	if err := e.usable(ctx, tx, m, user, amount); err != nil {
		return 0, "", err
	}
	return amount, currency, nil
}

// usable is what the database says: the method is ready, the payer is not shut
// out and a card has room.
func (e *Engine) usable(ctx context.Context, tx pgx.Tx, m Method, user, amount int64) error {
	reason, err := e.notReady(ctx, tx, m)
	if err != nil {
		return err
	}
	if reason != "" {
		return ErrNotOffered
	}
	ok, err := allowed(ctx, tx, m.ID, user)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotOffered
	}
	if m.Kind != KindCard {
		return nil
	}
	cards, err := e.cards(ctx, tx, m.ID, 0)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(cards, func(c Card) bool { return c.room(amount) }) {
		return ErrNotOffered
	}
	return nil
}

var errRollback = errors.New("rollback")

// Choices says what is due for an order and which methods can pay it now, in
// the owner's order. It changes nothing.
func (e *Engine) Choices(ctx context.Context, order string, user int64) ([]Choice, Due, error) {
	methods, err := e.Methods(ctx)
	if err != nil {
		return nil, Due{}, err
	}
	var due Due
	out := []Choice{}
	err = e.tx(ctx, func(tx pgx.Tx) error {
		var err error
		if due, err = e.c.Orders.Payable(ctx, tx, order, user); err != nil {
			return err
		}
		for _, m := range methods {
			amount, currency, err := e.offer(ctx, tx, m, due, user)
			if errors.Is(err, ErrNotOffered) {
				continue
			}
			if err != nil {
				return err
			}
			out = append(out, Choice{Kind: m.Kind, Label: m.Label, Note: m.Note, Asked: amount, AskedCurrency: currency})
		}
		return errRollback
	})
	if !errors.Is(err, errRollback) {
		return nil, due, err
	}
	return out, due, nil
}
