// Package bankfeed reads what the phone apps that forward a bank's SMS post to
// a bot: ForApp (github.com/erfjab/forapp, JSON) and Rikhtam (rikhtam.com, a
// form). It only reads; whether a deposit pays anything is kit/payments'.
//
// The rules follow amo-bot (MIT, see ../NOTICE.md), app/Modules/Payments/
// Deposits/Sources.
package bankfeed

import (
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The sources.
const (
	ForApp  = "forapp"
	Rikhtam = "rikhtam"
)

// ErrInvalid is a body that is not the source's.
var ErrInvalid = errors.New("bankfeed: not a deposit message")

// Deposit is one SMS as its source sent it.
type Deposit struct {
	Source     string
	ExternalID string // the source's own id: the same SMS carries the same one
	AmountRial int64  // 0: none read
	// Recognised: the source vouches it is money a bank took in.
	Recognised bool
	Test       bool // the source's own connection test
	ReceivedAt time.Time
	// Arrived is when the call first reached us, if it was kept and sent on
	// later; zero: now.
	Arrived time.Time
	Bank    string
	Sender  string
	Body    string
	// Invoice is the payment the owner attached it to in the source's app.
	Invoice string
}

const (
	idMax    = 100
	labelMax = 60
	bodyMax  = 2000
)

func cut(s string, n int) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(strings.TrimSpace(s), "\x00", ""), "")
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// moment reads Unix seconds, or gives now for a phone's broken clock.
func moment(sec int64, now time.Time) time.Time {
	if sec <= 0 || sec > now.AddDate(1, 0, 0).Unix() {
		return now
	}
	return time.Unix(sec, 0).UTC()
}

// whole is a sum in whole Rial: an integer, digits or a float with no
// fraction. ok is false for anything else that was sent.
func whole(v any) (int64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, true
	case float64:
		if x >= 0 && x < 1e15 && math.Floor(x) == x {
			return int64(x), true
		}
	case string:
		if x == "" {
			return 0, true
		}
		n, err := strconv.ParseInt(x, 10, 64)
		if err == nil && n >= 0 && len(x) <= 15 {
			return n, true
		}
	}
	return 0, false
}

// ParseForApp reads ForApp's JSON.
func ParseForApp(body []byte, now time.Time) (Deposit, error) {
	var in struct {
		ID         string `json:"id"`
		Test       bool   `json:"test"`
		Sender     string `json:"sender"`
		Bank       string `json:"bank"`
		Body       string `json:"body"`
		Amount     any    `json:"amount"`
		Unit       string `json:"unit"`
		IsDeposit  *bool  `json:"is_deposit"`
		ReceivedAt string `json:"received_at"`
		Millis     int64  `json:"received_at_ms"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return Deposit{}, ErrInvalid
	}
	id := strings.TrimSpace(in.ID)
	amount, ok := whole(in.Amount)
	if id == "" || len(id) > idMax || !ok {
		return Deposit{}, ErrInvalid
	}
	if in.Unit != "" && in.Unit != "rial" {
		amount = 0 // a sum in another unit counts as none read
	}
	at := now
	if in.Millis > 0 {
		at = moment(in.Millis/1000, now)
	} else if t, err := time.Parse(time.RFC3339, in.ReceivedAt); err == nil {
		at = moment(t.Unix(), now)
	}
	d := Deposit{Source: ForApp, ExternalID: cut(id, idMax), AmountRial: amount, Test: in.Test, ReceivedAt: at,
		Bank: cut(in.Bank, labelMax), Sender: cut(in.Sender, labelMax), Body: cut(in.Body, bodyMax)}
	d.Recognised = in.IsDeposit != nil && *in.IsDeposit && d.Bank != ""
	return d, nil
}

// ParseRikhtam reads Rikhtam's form. It sends only money that came in.
func ParseRikhtam(form url.Values, now time.Time) (Deposit, error) {
	uid := strings.TrimSpace(form.Get("uid"))
	test := form.Get("test") == "1"
	if test && uid == "" {
		return Deposit{Source: Rikhtam, Test: true, ReceivedAt: now}, nil
	}
	sum := form.Get("amount")
	if sum == "" {
		sum = form.Get("amount_rial")
	}
	amount, ok := whole(sum)
	if uid == "" || len(uid) > idMax || !ok {
		return Deposit{}, ErrInvalid
	}
	at := now
	for _, f := range []string{"sms_time", "ts"} {
		if n, err := strconv.ParseInt(form.Get(f), 10, 64); err == nil && n > 0 {
			at = moment(n, now)
			break
		}
	}
	return Deposit{Source: Rikhtam, ExternalID: uid, AmountRial: amount, Recognised: true, Test: test, ReceivedAt: at,
		Sender: "Rikhtam", Body: cut(form.Get("time")+" "+form.Get("account"), bodyMax), Invoice: cut(form.Get("invoice"), 32)}, nil
}
