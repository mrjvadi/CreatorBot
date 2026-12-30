package botui

import (
	"strings"
	"testing"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/wallet/internal/tonaddr"
)

func TestHarnessAddress(t *testing.T) {
	if _, err := tonaddr.Parse(testAddr); err != nil {
		t.Fatalf("test address invalid: %v", err)
	}
}

func TestParseTON(t *testing.T) {
	ok := map[string]int64{
		"1": 1e9, "0.5": 5e8, "2.25": 2_250_000_000, "۵": 5e9, "٣٫٥": 3_500_000_000, "۰٫۱": 1e8,
		"0.000000001": 1, " 7 ": 7e9, "۱۲.۵": 12_500_000_000,
	}
	for in, want := range ok {
		p, err := ParseTON(in)
		if err != nil || p.Minor() != want || p.Asset() != moneyv1.AssetTON {
			t.Errorf("%q: got %v %v, want %d", in, p, err, want)
		}
	}
	for _, in := range []string{"", "0", "0.0", "-1", "+1", "1e3", "1,5", "1.", ".5", "1.0000000001", "abc", "1 2", "9999999999999999999", "٫", "1٬000", "0x10", "NaN", "Inf"} {
		if _, err := ParseTON(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestParseUserID(t *testing.T) {
	if n, ok := ParseUserID(" ۱۲۳۴ "); !ok || n != 1234 {
		t.Fatal(n, ok)
	}
	for _, s := range []string{"", "0", "-5", "12a", "1.5", "1234567890123456"} {
		if _, ok := ParseUserID(s); ok {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestFormatAmount(t *testing.T) {
	cases := map[string]string{
		FormatAmount(moneyv1.MustNew("TON", 1_500_000_000)):     "1.5 TON",
		FormatAmount(moneyv1.MustNew("TON", 1)):                 "0.000000001 TON",
		FormatAmount(moneyv1.MustNew("CREDIT", 2e9)):            "2 اعتبار داخلی",
		FormatAmount(moneyv1.MustNew("TON", 1_250_000_000_000)): "1,250 TON",
		FormatAmount(moneyv1.MustNew("TON", 0)):                 "0 TON",
		codeNumber(moneyv1.MustNew("TON", 2_500_000_000)):       "2.5",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
}

// The wallet opens at the first /start (RecordStart), so the refusal asks the
// sender to have the recipient start this bot, and says no money moved.
func TestRecipientUnknownAsksTheRecipientToStartTheBot(t *testing.T) {
	txt := ErrTable()[walletv1.ReasonRecipientUnknown]
	for _, want := range []string{"/start", "پولی کم نشد"} {
		if !strings.Contains(txt, want) {
			t.Errorf("missing %q: %s", want, txt)
		}
	}
	if strings.Contains(txt, "شارژ") {
		t.Fatalf("a charge is not needed: %s", txt)
	}
}

// Every reason the platform's code posts to a user's account has its own words;
// none may fall back to the generic «تراکنش». The list is read off the posting
// sites (see reasonText).
func TestEveryKnownLedgerReasonHasItsOwnWords(t *testing.T) {
	known := []string{"topup", "hold.place", "hold.capture", "hold.release", "withdraw.hold", "withdraw.release",
		"withdraw.sent", "credit.grant", "payment", "purchase", "ads_budget", "ads_refund", "ads_payout"}
	for _, r := range known {
		for _, m := range []int64{5e8, -5e8} {
			e := walletv1.StatementEntry{Reason: r, Amount: moneyv1.MustNew("TON", m)}
			if got := describeEntry(e); got == unknownReasonText || got == "" {
				t.Errorf("reason %q (%d) falls back to %q", r, m, got)
			}
		}
	}
	for _, m := range []int64{5e8, -5e8} {
		for _, cp := range []string{"", "user:7:TON"} {
			e := walletv1.StatementEntry{Reason: "p2p", Counterparty: cp, Amount: moneyv1.MustNew("TON", m)}
			if describeEntry(e) == unknownReasonText {
				t.Errorf("p2p %q %d falls back", cp, m)
			}
		}
	}
	if describeEntry(walletv1.StatementEntry{Reason: "weird.internal", Amount: moneyv1.MustNew("TON", 1)}) != unknownReasonText {
		t.Error("an unknown reason must show the plain word")
	}
}
