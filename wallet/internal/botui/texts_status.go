package botui

import (
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
)

// withdrawalStatus is a withdrawal's state as a coloured word, with what the
// person needs to know about it. The operator's reason is free text: whoever
// shows the result escapes it.
func withdrawalStatus(w walletv1.Withdrawal) string {
	switch w.Status {
	case walletv1.WithdrawPending:
		return fa.Pending("در انتظار بررسی · قابل لغو")
	case walletv1.WithdrawProcessing:
		return fa.Pending("در حال پرداخت · دیگر قابل لغو نیست")
	case walletv1.WithdrawSent:
		return fa.Active("ارسال شد")
	case walletv1.WithdrawRejected:
		s := fa.Stopped("رد شد") + " · مبلغ به موجودی برگشت"
		if w.RejectReason != "" {
			s += "\n" + lReason + ": " + w.RejectReason
		}
		return s
	case walletv1.WithdrawCancelled:
		return fa.Cancelled("لغو شد") + " · مبلغ به موجودی برگشت"
	}
	return fa.Pending("نامشخص")
}

// topupStatus is a top-up request's state; the note is free text.
func topupStatus(t creatorv1.Topup) string {
	switch t.State {
	case "pending":
		return fa.Pending("در انتظار واریز")
	case "crediting":
		return fa.Pending("در حال اضافه شدن به کیف پول")
	case "approved":
		return fa.Active("واریز شد")
	case "rejected":
		if t.Note != "" {
			return fa.Stopped("رد شد") + " (" + t.Note + ")"
		}
		return fa.Stopped("رد شد")
	}
	return fa.Pending("نامشخص")
}

// counterpartyUser extracts the Telegram id from a ledger account id such as
// "user:123:TON"; "" when the other side is not a user.
func counterpartyUser(c string) string {
	parts := strings.Split(c, ":")
	if len(parts) >= 3 && parts[0] == "user" && allDigits(parts[1]) {
		return parts[1]
	}
	return ""
}

// reasonText is every ledger reason that can reach a user's statement, as it
// is written in the code that posts it:
//
//	p2p                      walletapi/p2p.go (handled below: it has a side)
//	topup                    creator/internal/api/api.go, creator -> user
//	hold.place               store/holds.go PlaceHold: creator reserves a purchase
//	hold.capture / .release  store/holds.go: purchase paid / reservation returned
//	withdraw.hold / .release store/withdrawals.go: request placed / cancelled or rejected
//	withdraw.sent            store/withdrawals.go (hold account, not the user's; kept for safety)
//	credit.grant             payapi/payapi.go
//	payment                  payapi/payapi.go default for a legacy deduct without a reason
//	ads_budget / ads_refund / ads_payout   ads/internal/service: campaign funding, its refund, a publisher payout
//	purchase                 creator payclient hold request (the label of the hold; never a posting reason, kept for safety)
var reasonText = map[string]string{
	"topup":            "شارژ کیف پول",
	"hold.place":       "رزرو مبلغ خرید ربات",
	"hold.capture":     "خرید ربات",
	"purchase":         "خرید ربات",
	"hold.release":     "بازگشت مبلغ خرید",
	"withdraw.hold":    "درخواست برداشت",
	"withdraw.release": "برگشت برداشت",
	"withdraw.sent":    "ارسال برداشت",
	"credit.grant":     "اعتبار هدیه",
	"payment":          "خرید",
	"ads_budget":       "بودجهٔ کمپین تبلیغات",
	"ads_refund":       "بازگشت بودجهٔ کمپین",
	"admin.refund":     "بازگشت وجه",
	"ads_payout":       "درآمد تبلیغات",
}

const unknownReasonText = "تراکنش"

// describeEntry maps a ledger reason to words. An unknown reason shows a plain
// word, never the internal string; the amount beside it says which way the
// money went.
func describeEntry(e walletv1.StatementEntry) string {
	if e.Reason == "p2p" {
		return describeTransfer(e.Amount.Minor() > 0, counterpartyUser(e.Counterparty))
	}
	if t, ok := reasonText[e.Reason]; ok {
		return t
	}
	return unknownReasonText
}

func describeTransfer(in bool, who string) string {
	switch {
	case in && who != "":
		return "از کاربر " + who
	case in:
		return "از کاربر دیگر"
	case who != "":
		return "به کاربر " + who
	}
	return "به کاربر دیگر"
}

// statementRow is when, what and how much. The direction is a word, not a sign:
// a sign next to digits is drawn on the wrong side of the number in a
// right-to-left line, so a sign alone can be read backwards.
func statementRow(e walletv1.StatementEntry, now time.Time) []string {
	m := e.Amount.Minor()
	word := sIn
	if m < 0 {
		word, m = sOut, -m
	}
	abs := FormatAmount(moneyv1.MustNew(e.Amount.Asset(), m))
	return []string{fa.Relative(e.At, now), describeEntry(e), sprintf(word, abs)}
}
