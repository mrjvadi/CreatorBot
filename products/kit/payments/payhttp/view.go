package payhttp

import (
	"context"
	"time"

	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/payments/card"
)

type fieldView struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Help     string `json:"help"`
	Kind     string `json:"kind"`
	Secret   bool   `json:"secret"`
	Required bool   `json:"required"`
	Max      int    `json:"max"`
}

type kindView struct {
	Kind          string      `json:"kind"`
	Label         string      `json:"label"`
	Note          string      `json:"note"`
	Online        bool        `json:"online"`
	Currency      string      `json:"currency"`
	Min           int64       `json:"min"`
	Max           int64       `json:"max"`
	PublicAddress bool        `json:"public_address"`
	Docs          string      `json:"docs"`
	CanTest       bool        `json:"can_test"`
	Unproven      bool        `json:"unproven"`
	Warning       string      `json:"warning"`
	Fields        []fieldView `json:"fields"`
}

type methodView struct {
	Kind               string            `json:"kind"`
	Label              string            `json:"label"`
	Note               string            `json:"note"`
	Enabled            bool              `json:"enabled"`
	Position           int               `json:"position"`
	Min                int64             `json:"min"`
	Max                int64             `json:"max"`
	MinAccountDays     int               `json:"min_account_days"`
	AutoApproveMinutes int               `json:"auto_approve_minutes"`
	Version            int64             `json:"version"`
	Ready              bool              `json:"ready"`
	Reason             string            `json:"reason"`
	ReasonText         string            `json:"reason_text"`
	Problem            string            `json:"problem"`
	Values             map[string]string `json:"values"`
	SecretsSet         []string          `json:"secrets_set"`
	WebhookURL         string            `json:"webhook_url"`
	DepositURL         string            `json:"deposit_url"`
}

type cardView struct {
	ID       int64  `json:"id"`
	Number   string `json:"number"` // masked
	Holder   string `json:"holder"`
	Bank     string `json:"bank"`
	DailyCap int64  `json:"daily_cap"`
	UsedDay  int64  `json:"used_today"`
	Enabled  bool   `json:"enabled"`
	Shown    bool   `json:"shown"`
}

func cardOf(c payments.Card) cardView {
	return cardView{ID: c.ID, Number: card.Mask(c.Number), Holder: c.Holder, Bank: c.Bank, DailyCap: c.DailyCap,
		UsedDay: c.Used, Enabled: c.Enabled, Shown: c.Shown}
}

type paymentView struct {
	ID            int64      `json:"id"`
	Code          string     `json:"code"`
	Order         string     `json:"order"`
	User          int64      `json:"user_id"`
	Kind          string     `json:"kind"`
	KindLabel     string     `json:"kind_label"`
	State         string     `json:"state"`
	Price         int64      `json:"price"`
	Currency      string     `json:"currency"`
	Asked         int64      `json:"asked"`
	AskedCurrency string     `json:"asked_currency"`
	Title         string     `json:"title"`
	Reference     string     `json:"reference"`
	ReceiptFile   string     `json:"receipt_file_id"`
	ReceiptKind   string     `json:"receipt_kind"`
	Card          *cardView  `json:"card"`
	HeldReason    string     `json:"held_reason"`
	HeldText      string     `json:"held_text"`
	MoneyIn       bool       `json:"money_in"`
	Late          bool       `json:"late"`
	Lapsed        bool       `json:"lapsed"`
	Test          bool       `json:"test"`
	DecidedBy     int64      `json:"decided_by"`
	DecidedAt     *time.Time `json:"decided_at"`
	CreatedAt     time.Time  `json:"created_at"`
}

func (a *Admin) paymentOf(ctx context.Context, p payments.Payment, cards []payments.Card) paymentView {
	v := paymentView{ID: p.ID, Code: p.Code, Order: p.Order, User: p.User, Kind: p.Kind,
		KindLabel: a.text(ctx, "pay."+p.Kind+".label"), State: string(p.State), Price: p.Price, Currency: p.Currency,
		Asked: p.Asked, AskedCurrency: p.AskedCurrency, Title: p.Title, Reference: p.Reference, ReceiptFile: p.ReceiptFile,
		ReceiptKind: p.ReceiptKind, HeldReason: p.HeldReason, MoneyIn: p.MoneyIn, Late: p.Late, Lapsed: p.Lapsed,
		Test: p.Test, DecidedBy: p.DecidedBy, CreatedAt: p.CreatedAt}
	if p.HeldReason != "" {
		v.HeldText = a.text(ctx, p.HeldReason)
	}
	if !p.DecidedAt.IsZero() {
		v.DecidedAt = &p.DecidedAt
	}
	for _, c := range cards {
		if c.ID == p.CardID {
			cv := cardOf(c)
			v.Card = &cv
		}
	}
	return v
}

type depositView struct {
	ID         int64     `json:"id"`
	Source     string    `json:"source"`
	AmountRial int64     `json:"amount_rial"`
	Bank       string    `json:"bank"`
	Sender     string    `json:"sender"`
	Body       string    `json:"body"`
	ReceivedAt time.Time `json:"received_at"`
	Status     string    `json:"status"`
	Note       string    `json:"note"`
	NoteText   string    `json:"note_text"`
	PaymentID  int64     `json:"payment_id"`
	// PaymentCode names that payment to people; "" when the SMS paid none.
	PaymentCode string `json:"payment_code"`
}
