package tonrate

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

type fakeReq struct {
	reply []byte
	err   error
	subj  string
	body  string
}

func (f *fakeReq) Request(_ context.Context, subject string, data []byte) ([]byte, error) {
	f.subj, f.body = subject, string(data)
	return f.reply, f.err
}

var now = time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

func reply(price int64, at time.Time) []byte {
	// baseprog stamps a Tehran wall clock: UTC+3:30.
	stamp := at.Add(3*time.Hour + 30*time.Minute).Format("2006-01-02 15:04:05")
	return []byte(fmt.Sprintf(`{"symbol":"gram","price":%d,"currency":"IRT","updated_at":%q}`, price, stamp))
}

func TestQuoteOwnerPricesAtFreshRate(t *testing.T) {
	// 1 TON = 250000 Toman: bot 50000 -> 0.2 TON, package 300000 -> 1.2 TON,
	// 1 GB RAM 100000 -> 0.4 TON.
	f := &fakeReq{reply: reply(250000, now.Add(-time.Minute))}
	c := &Client{Req: f, Now: func() time.Time { return now }}
	for toman, want := range map[int64]int64{
		50000:  200_000_000,
		300000: 1_200_000_000,
		100000: 400_000_000,
	} {
		_, nano, err := c.Quote(context.Background(), toman)
		if err != nil || nano != want {
			t.Errorf("Quote(%d) = %d, %v; want %d", toman, nano, err, want)
		}
	}
	if f.subj != Subject || f.body != `{"currency":"IRT","symbol":"gram"}` {
		t.Errorf("asked %s %s", f.subj, f.body)
	}
}

func TestQuoteRoundsUpNeverFloat(t *testing.T) {
	r := Rate{TomanPerTON: 300000}
	nano, err := r.NanoTON(50000) // 1/6 TON = 166666666.66.. nano
	if err != nil || nano != 166_666_667 {
		t.Fatalf("NanoTON = %d, %v; want ceil 166666667", nano, err)
	}
}

func TestStaleRateFailsClosed(t *testing.T) {
	f := &fakeReq{reply: reply(250000, now.Add(-MaxAge-time.Second))}
	c := &Client{Req: f, Now: func() time.Time { return now }}
	if _, _, err := c.Quote(context.Background(), 50000); !errors.Is(err, ErrNoRate) {
		t.Fatalf("stale quote err = %v, want ErrNoRate", err)
	}
}

func TestMissingRateFailsClosed(t *testing.T) {
	for name, f := range map[string]*fakeReq{
		"no responder": {err: errors.New("nats: no responders")},
		"empty reply":  {reply: []byte(`{}`)},
		"wrong symbol": {reply: []byte(`{"symbol":"bitcoin","price":1,"currency":"IRT","updated_at":"2026-12-31 15:29:00"}`)},
		"wrong unit":   {reply: []byte(`{"symbol":"gram","price":2,"currency":"USD","updated_at":"2026-12-31 15:29:00"}`)},
		"zero price":   {reply: reply(0, now)},
		"future stamp": {reply: reply(250000, now.Add(time.Hour))},
		"no stamp":     {reply: []byte(`{"symbol":"gram","price":250000,"currency":"IRT"}`)},
	} {
		c := &Client{Req: f, Now: func() time.Time { return now }}
		if _, _, err := c.Quote(context.Background(), 50000); !errors.Is(err, ErrNoRate) {
			t.Errorf("%s: err = %v, want ErrNoRate", name, err)
		}
	}
	var nilClient *Client
	if _, _, err := nilClient.Quote(context.Background(), 50000); !errors.Is(err, ErrNoRate) {
		t.Errorf("nil client: err = %v, want ErrNoRate", err)
	}
}

// Owner correction 2026-12-31: catalog prices are fixed TON. A rate move
// changes only the Toman display, never the charged nanoTON.
func TestFixedTONPriceRateMoveChangesDisplayOnly(t *testing.T) {
	if BotMonthlyNanoTON != 236079569 || Package10NanoTON != 1416477410 || RAMCPUMonthNanoTON != 472159137 {
		t.Fatalf("fixed prices moved: %d %d %d", BotMonthlyNanoTON, Package10NanoTON, RAMCPUMonthNanoTON)
	}
	// At the conversion rate the display is the owner's Toman numbers.
	for nano, want := range map[int64]int64{
		BotMonthlyNanoTON: 50000, Package10NanoTON: 300000, RAMCPUMonthNanoTON: 100000,
	} {
		got, err := DisplayAmount(nano, ConversionTomanPerTON)
		if err != nil || got != want {
			t.Errorf("DisplayAmount(%d, conversion rate) = %d, %v; want %d", nano, got, err, want)
		}
	}
	// TON rises: display rises, sale amount is the same constant.
	shown, err := DisplayAmount(BotMonthlyNanoTON, 220000)
	if err != nil || shown <= 50000 {
		t.Errorf("display at higher rate = %d, %v; want > 50000", shown, err)
	}
	if BotMonthlyNanoTON != 236079569 {
		t.Errorf("sale amount changed with rate: %d", BotMonthlyNanoTON)
	}
	if _, err := DisplayAmount(BotMonthlyNanoTON, 0); err == nil {
		t.Error("display without a rate must be refused")
	}
}
