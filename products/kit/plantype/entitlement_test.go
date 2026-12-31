package plantype

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time      { return c.t }
func (c *fakeClock) add(d time.Duration) { c.t = c.t.Add(d) }

func setup(t *testing.T) (*Resolver, ed25519.PrivateKey, *fakeClock) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	clk := &fakeClock{t: time.Unix(1_800_000_000, 0)}
	_, instPriv, _ := ed25519.GenerateKey(nil)
	r := &Resolver{InstanceID: "inst-1", IssuerKey: pub, InstanceKey: instPriv, ProofTTL: 5 * time.Minute, Now: clk.now}
	return r, priv, clk
}

func claim(plan string, clk *fakeClock, exp time.Duration, version uint64, nonce string) Claim {
	c := Claim{InstanceID: "inst-1", PlanType: plan, IssuedAt: clk.t, Version: version, Nonce: nonce}
	if exp > 0 {
		c.ExpiresAt = clk.t.Add(exp)
	}
	return c
}

func mustApply(t *testing.T, r *Resolver, priv ed25519.PrivateKey, c Claim) {
	t.Helper()
	sc, err := Sign(priv, c)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Apply(sc); err != nil {
		t.Fatal(err)
	}
}

// Free -> paid -> expiry -> free, all live, no restart, missed event:
// expiry flips by expires_at alone.
func TestExpiryFlipsToFreeWithoutEvent(t *testing.T) {
	r, priv, clk := setup(t)
	if r.Plan() != "free" || !Gate(r.Plan()) {
		t.Fatal("no proof must fail closed to free, lock used")
	}
	mustApply(t, r, priv, claim("paid", clk, 30*24*time.Hour, 1, "n1"))
	if r.Plan() != "paid" || Gate(r.Plan()) {
		t.Fatal("paid: mandatory join must not be used")
	}
	r.ProofTTL = 40 * 24 * time.Hour // isolate expires_at from proof TTL
	clk.add(31 * 24 * time.Hour)     // past expiry, no change event delivered
	if r.Plan() != "free" || !Gate(r.Plan()) {
		t.Fatal("expired paid must flip to free by expires_at check")
	}
}

// Renewal before expiry extends; downgrade event applies immediately.
func TestRenewalAndDowngrade(t *testing.T) {
	r, priv, clk := setup(t)
	mustApply(t, r, priv, claim("paid", clk, time.Hour, 1, "n1"))
	clk.add(50 * time.Minute)
	mustApply(t, r, priv, claim("paid", clk, 30*24*time.Hour, 2, "n2")) // renewal
	clk.add(2 * time.Hour)
	mustApply(t, r, priv, claim("paid", clk, 30*24*time.Hour, 3, "n3")) // fresh proof
	if r.Plan() != "paid" {
		t.Fatal("renewal must extend past first expiry")
	}
	mustApply(t, r, priv, claim("free", clk, 0, 4, "n4")) // downgrade event
	if r.Plan() != "free" {
		t.Fatal("free event must apply immediately")
	}
}

// No fresh proof within TTL -> free, even before expires_at.
func TestProofTTLFailClosed(t *testing.T) {
	r, priv, clk := setup(t)
	mustApply(t, r, priv, claim("paid", clk, 30*24*time.Hour, 1, "n1"))
	clk.add(6 * time.Minute) // issuer unreachable, no refresh
	if r.Plan() != "free" {
		t.Fatal("stale proof must fail closed to free")
	}
}

func TestForgedStaleReplayForeign(t *testing.T) {
	r, priv, clk := setup(t)
	_, otherPriv, _ := ed25519.GenerateKey(nil)
	forged, _ := Sign(otherPriv, claim("paid", clk, time.Hour, 1, "f1"))
	if err := r.Apply(forged); err == nil {
		t.Fatal("forged claim accepted")
	}
	foreign := claim("paid", clk, time.Hour, 1, "f2")
	foreign.InstanceID = "inst-2"
	sc, _ := Sign(priv, foreign)
	if err := r.Apply(sc); err == nil {
		t.Fatal("foreign instance claim accepted")
	}
	mustApply(t, r, priv, claim("paid", clk, time.Hour, 5, "n5"))
	replay, _ := Sign(priv, claim("paid", clk, time.Hour, 5, "n5"))
	if err := r.Apply(replay); err == nil {
		t.Fatal("replay accepted")
	}
	stale, _ := Sign(priv, claim("free", clk, 0, 4, "n4"))
	if err := r.Apply(stale); err == nil {
		t.Fatal("stale version accepted")
	}
	if r.Plan() != "paid" {
		t.Fatal("rejected claims must change nothing")
	}
}

type fakeReq struct{ reply []byte }

func (f fakeReq) Request(ctx context.Context, subject string, payload []byte) ([]byte, error) {
	if subject != SubjectGet {
		return nil, errSubject
	}
	var q getRequest
	if json.Unmarshal(payload, &q) != nil || q.InstanceID != "inst-1" {
		return nil, errSubject
	}
	return f.reply, nil
}

var errSubject = &subjectError{}

type subjectError struct{}

func (*subjectError) Error() string { return "bad subject/instance" }

func TestRefreshQuery(t *testing.T) {
	r, priv, clk := setup(t)
	sc, _ := Sign(priv, claim("paid", clk, time.Hour, 1, "n1"))
	reply, _ := json.Marshal(sc)
	if err := r.Refresh(context.Background(), fakeReq{reply}); err != nil {
		t.Fatal(err)
	}
	if r.Plan() != "paid" {
		t.Fatal("query answer must apply")
	}
}

// Restart replay: a captured old paid claim is too old to re-apply.
func TestRestartReplayOldClaimRejected(t *testing.T) {
	r, priv, clk := setup(t)
	old, _ := Sign(priv, claim("paid", clk, 30*24*time.Hour, 1, "n1"))
	clk.add(time.Hour)
	fresh := &Resolver{InstanceID: "inst-1", IssuerKey: r.IssuerKey, ProofTTL: 5 * time.Minute, Now: clk.now}
	if err := fresh.Apply(old); err == nil {
		t.Fatal("old claim accepted after restart")
	}
	if fresh.Plan() != "free" {
		t.Fatal("restart without fresh proof must be free")
	}
}

func TestZeroExpiryPaidAndFutureRejected(t *testing.T) {
	r, priv, clk := setup(t)
	sc, _ := Sign(priv, claim("paid", clk, 0, 1, "n1"))
	if err := r.Apply(sc); err == nil {
		t.Fatal("paid without expires_at accepted")
	}
	future := claim("paid", clk, time.Hour, 2, "n2")
	future.IssuedAt = clk.t.Add(time.Hour)
	sc, _ = Sign(priv, future)
	if err := r.Apply(sc); err == nil {
		t.Fatal("future claim accepted")
	}
}

// Refresh contract: issuer mints fresh version+nonce per query, so the
// second refresh keeps paid alive past the first proof TTL.
func TestSecondRefreshWithIssuerMinting(t *testing.T) {
	r, priv, clk := setup(t)
	version := uint64(0)
	iss := &Issuer{Key: priv, Now: clk.now,
		Version: func(string) (uint64, error) { version++; return version, nil },
		Nonce:   func() string { return string(rune('a' + version)) }}
	reply := func() fakeReq {
		b, err := iss.HandleGet("inst-1", "paid", clk.t.Add(30*24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return fakeReq{b}
	}
	if err := r.Refresh(context.Background(), reply()); err != nil {
		t.Fatal(err)
	}
	clk.add(4 * time.Minute)
	if err := r.Refresh(context.Background(), reply()); err != nil {
		t.Fatal(err)
	}
	clk.add(4 * time.Minute) // 8 min after first proof, 4 after second
	if r.Plan() != "paid" {
		t.Fatal("second refresh must keep paid proof fresh")
	}
}
