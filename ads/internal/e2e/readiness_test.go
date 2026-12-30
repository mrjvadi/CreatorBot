package e2e_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/ads/internal/auth"
	"github.com/mrjvadi/ads/internal/clients"
	"github.com/mrjvadi/ads/internal/service"
	"github.com/mrjvadi/ads/internal/store"
)

type noWallet struct{}

func (noWallet) Transfer(context.Context, string, string, string, moneyv1.Positive, string) error {
	return nil
}
func (noWallet) Balance(context.Context, string) (walletv1.BalanceReply, error) {
	return walletv1.BalanceReply{}, nil
}

// fakeMemberbot answers the pool's queries the way memberbotd does.
type fakeMemberbot struct{ covered atomic.Bool }

func (f *fakeMemberbot) serve(t *testing.T, c *natsx.Conn) {
	t.Helper()
	reg := func(subject string, h natsx.Handler) {
		if err := c.QueueRespond(subject, memberv1.SubjQueue, h); err != nil {
			t.Fatal(err)
		}
	}
	reg(memberv1.SubjStanding, func(context.Context, []byte) (any, error) {
		return errorsv1.Ok(memberv1.StandingReply{Covered: f.covered.Load(), Bots: []memberv1.BotStanding{{Username: "m1_bot", Admin: f.covered.Load(), CanInvite: f.covered.Load()}}}), nil
	})
	reg(memberv1.SubjSuggest, func(_ context.Context, body []byte) (any, error) {
		req, _ := natsx.Decode[memberv1.SuggestRequest](body)
		var bots []memberv1.Suggestion
		for i := 1; i <= req.Count(); i++ {
			u := fmt.Sprintf("m%d_bot", i)
			bots = append(bots, memberv1.Suggestion{Username: u, Chats: i, ChecksPerHour: 10 * i, AddURL: memberv1.AddURL(u)})
		}
		return errorsv1.Ok(memberv1.SuggestReply{Bots: bots}), nil
	})
	reg(memberv1.SubjAdminPool, func(context.Context, []byte) (any, error) {
		return errorsv1.Ok(memberv1.PoolReply{Bots: []memberv1.PoolBot{{Username: "m1_bot", Chats: 1, ChecksPerHour: 10, Healthy: true}}}), nil
	})
}

func TestAnUncoveredCampaignGetsTheBotsAndTheStandingEventActivatesItOnce(t *testing.T) {
	admin := os.Getenv("ADS_E2E_PG_ADMIN_DSN")
	if admin == "" {
		t.Skip("ADS_E2E_PG_ADMIN_DSN is not set")
	}
	natsBin := os.Getenv("NATS_SERVER_BIN")
	if natsBin == "" {
		p, err := exec.LookPath("nats-server")
		if err != nil {
			t.Skip("NATS_SERVER_BIN is not set and nats-server is not on PATH")
		}
		natsBin = p
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	adsDSN := db(t, admin, fmt.Sprintf("ads_ready_%d", time.Now().UnixNano()%1_000_000_000), "../../migrations")
	port := freePort(t)
	start(t, "nats-server", nil, natsBin, "-a", "127.0.0.1", "-p", fmt.Sprint(port))
	waitTCP(t, port)
	url := fmt.Sprintf("nats://127.0.0.1:%d", port)

	memberConn, err := natsx.Connect(url, "memberbot-fake", quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer memberConn.Close()
	bot := &fakeMemberbot{}
	bot.serve(t, memberConn)

	adsConn, err := natsx.Connect(url, "ads-under-test", quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer adsConn.Close()
	st, err := store.Open(ctx, adsDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	const secret = "e2e-secret"
	cl, err := clients.New(adsConn, "ads", auth.ComputeServiceKey(secret, "ads"))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := service.New(st, creatorFake{}, noWallet{}, nil, auth.New(secret, "panel"), func() time.Time { return time.Now().UTC() },
		service.Config{Key: priv, AdsAccount: "system:ads", Revenue: "system:revenue"}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	svc.SetStanding(cl)
	var mu sync.Mutex
	var notices []adsv1.Readiness
	svc.OnReadiness(func(_ context.Context, _ adsv1.Campaign, r adsv1.Readiness) {
		mu.Lock()
		defer mu.Unlock()
		notices = append(notices, r)
	})
	if err := adsConn.QueueRespond(memberv1.SubjStandingChanged, adsv1.SubjQueue, func(ctx context.Context, body []byte) (any, error) {
		ev, err := natsx.Decode[memberv1.StandingChanged](body)
		if err == nil {
			err = svc.StandingEvent(ctx, ev)
		}
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}

	hub := adsv1.Caller{ServiceID: "panel", ServiceKey: auth.ComputeServiceKey(secret, "panel")}
	settings, err := st.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c, err := svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: hub, User: "user:5", ChatID: -777, Title: "x", JoinURL: "https://t.me/+x",
		PricePer100: adsv1.Money{Asset: settings.Asset, Minor: 1000}, Key: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Readiness != adsv1.ReadinessNeeds {
		t.Fatalf("uncovered chat: readiness %q", c.Readiness)
	}
	r, err := svc.Readiness(ctx, adsv1.ReadinessRequest{Caller: hub, User: "user:5", ID: c.ID})
	if err != nil || len(r.Bots) != 3 || r.Bots[0].AddURL != memberv1.AddURL("m1_bot") {
		t.Fatalf("suggestions over the wire: %+v %v", r, err)
	}
	if pool, err := svc.MemberPool(ctx, adsv1.AdminRequest{Caller: hub}); err != nil || len(pool.Bots) != 1 || pool.Unavailable {
		t.Fatalf("pool over the wire: %+v %v", pool, err)
	}

	// The bot becomes admin; the event reaches ads in its queue.
	bot.covered.Store(true)
	pub, err := natsx.Connect(url, "memberbot-publisher", quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	if err := pub.Publish(ctx, memberv1.SubjStandingChanged, memberv1.StandingChanged{ChatID: -777, Covered: true, At: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if got, _ := st.Campaign(ctx, c.ID); got.Readiness == store.ReadinessCovered {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	got, err := st.Campaign(ctx, c.ID)
	if err != nil || got.Readiness != store.ReadinessCovered {
		t.Fatalf("after the event: %+v %v", got.Readiness, err)
	}
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(notices) != 2 || notices[0].State != adsv1.ReadinessNeeds || notices[1].State != adsv1.ReadinessCovered {
		t.Fatalf("want one needs notice then one covered notice, got %+v", notices)
	}
}
