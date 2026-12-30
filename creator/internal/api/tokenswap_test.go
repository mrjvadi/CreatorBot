package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/creator/internal/api"
	"github.com/mrjvadi/creator/internal/tokenswap"
)

// «تعویض ربات», against the real store and the real runner, with the agent
// faked. What is pinned: who may ask, every refusal and its word, that the
// stored settings change ONLY when the agent says the new container is healthy,
// that every crash of creator in the middle is repaired by sending the same key,
// and that the token is nowhere it must not be.

const (
	oldToken = "111111111:OLDtokenOLDtokenOLDtokenOLDtoken_1"
	newToken = "222222222:NEWtokenNEWtokenNEWtokenNEWtoken_1"
	thirdTok = "333333333:THRDtokenTHRDtokenTHRDtokenTHRD_1"
)

type swapCall struct {
	Server, Key, Instance, Artifact, Version string
	Settings                                 string
}

type fakeSwapAgent struct {
	mu     sync.Mutex
	calls  []swapCall
	err    error
	reply  agentv1.UpgradeReply
	status *agentv1.UpgradeStatus
	asked  int
}

func (f *fakeSwapAgent) UpgradeSettings(_ context.Context, server, key, inst, artifact, version string, settings json.RawMessage) (agentv1.UpgradeReply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, swapCall{server, key, inst, artifact, version, string(settings)})
	if f.err != nil {
		return agentv1.UpgradeReply{}, f.err
	}
	return f.reply, nil
}

func (f *fakeSwapAgent) UpgradeStatus(context.Context, string, string) (*agentv1.UpgradeStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	return f.status, nil
}

func (f *fakeSwapAgent) sent() []swapCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]swapCall(nil), f.calls...)
}

type swapRig struct {
	*rig
	ag   *fakeSwapAgent
	logs *bytes.Buffer
	inst string
}

func (r *rig) swapRunner(t *testing.T, ag tokenswap.Agent) *tokenswap.Runner {
	t.Helper()
	run, err := tokenswap.New(r.store, ag, func() time.Time { return r.now }, tokenswap.Config{}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// newSwapRig buys a running bot (@myfilesbot, settings with an extra key) for
// user:7.
func newSwapRig(t *testing.T) *swapRig {
	t.Helper()
	r := setup(t)
	ctx := context.Background()
	if _, err := r.api.Purchase(ctx, creatorv1.PurchaseRequest{
		Caller: r.hub, User: "user:7", Plan: "plan_free", Key: "k0", Title: "Files", Username: "@MyFilesBot",
		Settings: json.RawMessage(`{"bot_token":"` + oldToken + `","lang":"fa"}`),
	}); err != nil {
		t.Fatal(err)
	}
	r.sweep(t)
	r.sweep(t)
	list, err := r.api.Instances(ctx, creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	if err != nil || len(list.Items) != 1 || list.Items[0].Health != api.HealthHealthy {
		t.Fatalf("instances: %+v %v", list, err)
	}
	// The saga completed it on a server that holds the image; the instance
	// reports running (the fake provisioner says so).
	if _, err := r.store.Pool().Exec(ctx, `update instances set observed = 'running', observed_at = $1`, r.now); err != nil {
		t.Fatal(err)
	}
	return &swapRig{rig: r, ag: &fakeSwapAgent{}, logs: &bytes.Buffer{}, inst: list.Items[0].ID}
}

func (s *swapRig) set(t *testing.T, user, key, username, token string) (creatorv1.InstanceToken, error) {
	t.Helper()
	return s.api.InstanceTokenSet(context.Background(), creatorv1.SetInstanceToken{
		Caller: s.hub, User: user, Instance: s.inst, Token: token, Username: username, Key: key})
}

func (s *swapRig) report(t *testing.T, key, phase, outcome, reason string) {
	t.Helper()
	if _, err := s.store.Pool().Exec(context.Background(), `
		update instances set upgrade_key = $2, upgrade_phase = $3, upgrade_outcome = nullif($4, ''), upgrade_reason = nullif($5, '')
		 where id = $1`, s.inst, key, phase, outcome, reason); err != nil {
		t.Fatal(err)
	}
}

func (s *swapRig) swapState(t *testing.T) (state, reason string, sealedNull bool) {
	t.Helper()
	if err := s.store.Pool().QueryRow(context.Background(),
		`select state, reason, new_settings_enc is null from token_swaps order by created_at desc limit 1`).Scan(&state, &reason, &sealedNull); err != nil {
		t.Fatal(err)
	}
	return
}

// storedToken is what a re-provision would give the bot: the purchase's
// settings, opened.
func (s *swapRig) storedSettings(t *testing.T) map[string]string {
	t.Helper()
	p, err := s.store.PurchaseForInstanceSettings(context.Background(), s.inst)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	if err := json.Unmarshal(p, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func (s *swapRig) username(t *testing.T) string {
	t.Helper()
	v, err := s.api.InstanceToken(context.Background(), creatorv1.InstanceRequest{Caller: s.hub, User: "user:7", Instance: s.inst})
	if err != nil {
		t.Fatal(err)
	}
	return v.Username
}

func wantFault(t *testing.T, err error, c, reason string) {
	t.Helper()
	if err == nil {
		t.Fatalf("accepted; want %s/%s", c, reason)
	}
	if gc, gr := code(err); gc != c || gr != reason {
		t.Fatalf("got %s/%s (%v), want %s/%s", gc, gr, err, c, reason)
	}
}

func TestTokenSubjectsAreForTheOwnerThroughATrustedCaller(t *testing.T) {
	s := newSwapRig(t)
	ctx := context.Background()
	bad := creatorv1.Caller{ServiceID: "panel", ServiceKey: "wrong"}
	if _, err := s.api.InstanceTokenSet(ctx, creatorv1.SetInstanceToken{Caller: bad, User: "user:7", Instance: s.inst, Token: newToken, Username: "newbot", Key: "k"}); err == nil {
		t.Fatal("a wrong key was accepted")
	} else if c, _ := code(err); c != "unauthenticated" {
		t.Fatalf("code = %s", c)
	}
	if _, err := s.api.InstanceToken(ctx, creatorv1.InstanceRequest{Caller: s.hub, Instance: s.inst}); err == nil {
		t.Fatal("a query with no user")
	}
	// Not yours and does not exist are one answer, for the query and the command.
	_, err := s.set(t, "user:99", "k1", "newbot", newToken)
	wantFault(t, err, "not_found", creatorv1.ReasonNotOwner)
	_, err = s.api.InstanceToken(ctx, creatorv1.InstanceRequest{Caller: s.hub, User: "user:99", Instance: s.inst})
	wantFault(t, err, "not_found", creatorv1.ReasonNotOwner)
	_, err = s.api.InstanceTokenSet(ctx, creatorv1.SetInstanceToken{Caller: s.hub, User: "user:7", Instance: "inst_nope", Token: newToken, Username: "newbot", Key: "k"})
	wantFault(t, err, "not_found", creatorv1.ReasonNotOwner)
	if n := s.count(t); n != 0 {
		t.Fatalf("%d changes recorded by refused requests", n)
	}
}

func (s *swapRig) count(t *testing.T) (n int) {
	t.Helper()
	if err := s.store.Pool().QueryRow(context.Background(), `select count(*) from token_swaps`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return
}

func TestEveryRefusalHasItsWordAndRecordsNothing(t *testing.T) {
	s := newSwapRig(t)
	ctx := context.Background()

	// Not a token / no username.
	_, err := s.set(t, "user:7", "k", "newbot", "123:abc")
	wantFault(t, err, "invalid_argument", creatorv1.ReasonBadToken)
	_, err = s.set(t, "user:7", "k", "", newToken)
	wantFault(t, err, "invalid_argument", creatorv1.ReasonBadToken)
	if err != nil && strings.Contains(err.Error(), newToken) {
		t.Fatal("the error carries the token")
	}

	// The new bot already serves another instance (any case) or is being bought.
	if _, err := s.api.Purchase(ctx, creatorv1.PurchaseRequest{Caller: s.hub, User: "user:8", Plan: "plan_free", Key: "o1", Username: "TakenBot",
		Settings: json.RawMessage(`{"bot_token":"` + thirdTok + `"}`)}); err != nil {
		t.Fatal(err)
	}
	_, err = s.set(t, "user:7", "k", "takenbot", newToken)
	wantFault(t, err, "failed_precondition", creatorv1.ReasonBotAlreadyActive)

	// Not running: a suspended bot is not changed.
	if _, err := s.store.Pool().Exec(ctx, `update instances set desired = 'stopped' where id = $1`, s.inst); err != nil {
		t.Fatal(err)
	}
	_, err = s.set(t, "user:7", "k", "newbot", newToken)
	wantFault(t, err, "failed_precondition", creatorv1.ReasonInstanceNotRunning)
	if _, err := s.store.Pool().Exec(ctx, `update instances set desired = 'running' where id = $1`, s.inst); err != nil {
		t.Fatal(err)
	}

	// A server that does not hold the image right now.
	if _, err := s.store.Pool().Exec(ctx, `update servers set images = '{}'`); err != nil {
		t.Fatal(err)
	}
	_, err = s.set(t, "user:7", "k", "newbot", newToken)
	wantFault(t, err, "failed_precondition", creatorv1.ReasonNotPreparedOnServer)
	if _, err := s.store.Pool().Exec(ctx, `update servers set images = array['r/u@sha256:1']`); err != nil {
		t.Fatal(err)
	}

	// A release change in flight.
	s.addRelease(t, "ver_2", "1.1.0", start.Add(time.Hour))
	if _, err := s.store.Pool().Exec(ctx, `update servers set images = images || array['r/u@sha256:ver_2']`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.api.InstanceVersionSet(ctx, creatorv1.SetInstanceVersion{Caller: s.hub, User: "user:7", Instance: s.inst, VersionID: "ver_2", Key: "v"}); err != nil {
		t.Fatal(err)
	}
	_, err = s.set(t, "user:7", "k", "newbot", newToken)
	wantFault(t, err, "failed_precondition", creatorv1.ReasonChangeInProgress)
	if _, err := s.store.Pool().Exec(ctx, `delete from rollout_items; delete from rollouts`); err != nil {
		t.Fatal(err)
	}

	if n := s.count(t); n != 0 {
		t.Fatalf("%d changes recorded by refused requests", n)
	}
}

func TestOneChangeAtATimeTheSameKeyIsTheSameChangeAndTheDailyLimit(t *testing.T) {
	s := newSwapRig(t)
	ctx := context.Background()
	first, err := s.set(t, "user:7", "k1", "NewBot", newToken)
	if err != nil || first.InFlight == nil || first.InFlight.State != creatorv1.TokenSwapping ||
		first.InFlight.FromUsername != "MyFilesBot" || first.InFlight.ToUsername != "NewBot" || first.ChangesUsed != 1 {
		t.Fatalf("first: %+v %v", first, err)
	}
	if first.Username != "MyFilesBot" {
		t.Fatalf("the bot changes only when the change succeeds, not when it is recorded: %q", first.Username)
	}
	again, err := s.set(t, "user:7", "k1", "NewBot", newToken)
	if err != nil || again.InFlight == nil || again.InFlight.ID != first.InFlight.ID || again.ChangesUsed != 1 {
		t.Fatalf("repeat: %+v %v", again, err)
	}
	_, err = s.set(t, "user:7", "k2", "OtherNewBot", thirdTok)
	wantFault(t, err, "failed_precondition", creatorv1.ReasonSwapInProgress)

	// And the other way: a release change is refused while the token changes.
	s.addRelease(t, "ver_2", "1.1.0", start.Add(time.Hour))
	if _, err := s.store.Pool().Exec(ctx, `update servers set images = images || array['r/u@sha256:ver_2']`); err != nil {
		t.Fatal(err)
	}
	_, err = s.api.InstanceVersionSet(ctx, creatorv1.SetInstanceVersion{Caller: s.hub, User: "user:7", Instance: s.inst, VersionID: "ver_2", Key: "v"})
	wantFault(t, err, "failed_precondition", creatorv1.ReasonChangeInProgress)

	// The limit: three changes in 24 hours, then the word for it.
	if _, err := s.store.Pool().Exec(ctx, `update token_swaps set state = 'rolled_back', new_settings_enc = null, finished_at = now()`); err != nil {
		t.Fatal(err)
	}
	for i := 2; i <= 3; i++ {
		if _, err := s.set(t, "user:7", fmt.Sprintf("k%d", i), fmt.Sprintf("Bot%d", i), newToken); err != nil {
			t.Fatalf("change %d: %v", i, err)
		}
		if _, err := s.store.Pool().Exec(ctx, `update token_swaps set state = 'rolled_back', new_settings_enc = null, finished_at = now() where state = 'swapping'`); err != nil {
			t.Fatal(err)
		}
	}
	_, err = s.set(t, "user:7", "k4", "Bot4", newToken)
	wantFault(t, err, "failed_precondition", creatorv1.ReasonSwapLimit)
	// A day later it is allowed again.
	s.now = s.now.Add(25 * time.Hour)
	if _, err := s.set(t, "user:7", "k5", "Bot5", newToken); err != nil {
		t.Fatalf("after the window: %v", err)
	}
}

func TestTheRunnerSendsTheRecordedChangeWithTheSameKeyAndMergedSettings(t *testing.T) {
	s := newSwapRig(t)
	ctx := context.Background()
	v, err := s.set(t, "user:7", "k1", "NewBot", newToken)
	if err != nil {
		t.Fatal(err)
	}
	run := s.swapRunner(t, s.ag)
	if err := run.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	calls := s.ag.sent()
	if len(calls) != 1 {
		t.Fatalf("calls: %+v", calls)
	}
	c := calls[0]
	if c.Key != "ts:"+v.InFlight.ID || c.Instance != s.inst || c.Server != "srv_1" || c.Artifact != "r/u@sha256:1" || c.Version != "1.0.0" {
		t.Fatalf("command: %+v", c)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(c.Settings), &got); err != nil || got["bot_token"] != newToken || got["lang"] != "fa" {
		t.Fatalf("settings: %q (%v)", c.Settings, err)
	}
	// Nothing is stored as the new bot before the agent says so.
	if st := s.storedSettings(t); st["bot_token"] != oldToken || s.username(t) != "MyFilesBot" {
		t.Fatalf("stored too early: %v / %s", st, s.username(t))
	}
	// A pass right after sends nothing more; a pass after the resend interval does, with the same key.
	_ = run.Tick(ctx)
	if len(s.ag.sent()) != 1 {
		t.Fatal("sent again at once")
	}
	s.now = s.now.Add(31 * time.Second)
	_ = run.Tick(ctx)
	if calls = s.ag.sent(); len(calls) != 2 || calls[1].Key != c.Key {
		t.Fatalf("resend: %+v", calls)
	}
}

func TestSuccessStoresTheNewSettingsAndBotInOneStepAndErasesTheToken(t *testing.T) {
	s := newSwapRig(t)
	ctx := context.Background()
	v, _ := s.set(t, "user:7", "k1", "NewBot", newToken)
	run := s.swapRunner(t, s.ag)
	_ = run.Tick(ctx)
	key := "ts:" + v.InFlight.ID

	s.report(t, key, "verifying", "", "")
	_ = run.Tick(ctx)
	if cur, _ := s.api.InstanceToken(ctx, creatorv1.InstanceRequest{Caller: s.hub, User: "user:7", Instance: s.inst}); cur.InFlight == nil || cur.InFlight.Phase != "verifying" {
		t.Fatalf("live phase: %+v", cur)
	}
	if st := s.storedSettings(t); st["bot_token"] != oldToken {
		t.Fatal("the settings changed before the gate passed")
	}

	s.report(t, key, "done", "succeeded", "")
	_ = run.Tick(ctx)
	state, _, erased := s.swapState(t)
	if state != "done" || !erased {
		t.Fatalf("state=%s erased=%v", state, erased)
	}
	if st := s.storedSettings(t); st["bot_token"] != newToken || st["lang"] != "fa" {
		t.Fatalf("stored settings: %v", st)
	}
	if got := s.username(t); got != "NewBot" {
		t.Fatalf("username = %q", got)
	}
	cur, _ := s.api.InstanceToken(ctx, creatorv1.InstanceRequest{Caller: s.hub, User: "user:7", Instance: s.inst})
	if cur.InFlight != nil || cur.Last == nil || cur.Last.State != creatorv1.TokenDone || cur.Last.ToUsername != "NewBot" {
		t.Fatalf("view: %+v", cur)
	}
	// The old bot is free again and the new one is taken, for a buyer.
	if _, err := s.api.Purchase(ctx, creatorv1.PurchaseRequest{Caller: s.hub, User: "user:9", Plan: "plan_free", Key: "b1", Username: "myfilesbot", Settings: json.RawMessage(`{}`)}); err != nil {
		t.Fatalf("the old bot should be free: %v", err)
	}
	_, err := s.api.Purchase(ctx, creatorv1.PurchaseRequest{Caller: s.hub, User: "user:9", Plan: "plan_pro", Key: "b2", Username: "newbot", Settings: json.RawMessage(`{}`)})
	wantFault(t, err, "failed_precondition", creatorv1.ReasonBotAlreadyActive)
	// A later ordinary tick does nothing more.
	n := len(s.ag.sent())
	_ = run.Tick(ctx)
	if len(s.ag.sent()) != n {
		t.Fatal("a finished change was sent again")
	}
}

func TestARolledBackChangeLeavesTheOldTokenAndBotAndErasesTheRejectedOne(t *testing.T) {
	for _, tc := range []struct{ outcome, reason string }{
		{"rolled_back", "unhealthy"}, {"rolled_back", "config_invalid"}, {"failed", "rollback_unhealthy"},
	} {
		tc := tc
		t.Run(tc.outcome+"/"+tc.reason, func(t *testing.T) {
			s := newSwapRig(t)
			ctx := context.Background()
			v, _ := s.set(t, "user:7", "k1", "NewBot", newToken)
			run := s.swapRunner(t, s.ag)
			_ = run.Tick(ctx)
			s.report(t, "ts:"+v.InFlight.ID, "done", tc.outcome, tc.reason)
			_ = run.Tick(ctx)
			state, reason, erased := s.swapState(t)
			want := map[string]string{"rolled_back": "rolled_back", "failed": "failed"}[tc.outcome]
			if state != want || reason != tc.reason || !erased {
				t.Fatalf("%v: state=%s reason=%s erased=%v", tc, state, reason, erased)
			}
			if st := s.storedSettings(t); st["bot_token"] != oldToken {
				t.Fatalf("%v: the old token was lost: %v", tc, st)
			}
			if s.username(t) != "MyFilesBot" {
				t.Fatalf("%v: the bot changed", tc)
			}
			// Free to try again with another bot.
			if tc.outcome == "rolled_back" {
				if _, err := s.set(t, "user:7", "k2", "Another", thirdTok); err != nil {
					t.Fatalf("%v: retry: %v", tc, err)
				}
			}
		})
	}
}

// A creatord that dies at any point repairs itself by sending the same key,
// because the runner holds no state.
func TestACreatorCrashAtAnyPointIsRepairedWithTheSameKey(t *testing.T) {
	ctx := context.Background()

	t.Run("after recording, before sending", func(t *testing.T) {
		s := newSwapRig(t)
		v, _ := s.set(t, "user:7", "k1", "NewBot", newToken)
		// (the process dies here; a new one starts)
		_ = s.swapRunner(t, s.ag).Tick(ctx)
		if c := s.ag.sent(); len(c) != 1 || c[0].Key != "ts:"+v.InFlight.ID {
			t.Fatalf("calls: %+v", c)
		}
	})

	t.Run("after sending, before noting it was sent", func(t *testing.T) {
		s := newSwapRig(t)
		v, _ := s.set(t, "user:7", "k1", "NewBot", newToken)
		_ = s.swapRunner(t, s.ag).Tick(ctx)
		// Pretend the "sent" mark never reached the database.
		if _, err := s.store.Pool().Exec(ctx, `update token_swaps set last_sent_at = null, attempt = 1`); err != nil {
			t.Fatal(err)
		}
		_ = s.swapRunner(t, s.ag).Tick(ctx) // a fresh process
		c := s.ag.sent()
		if len(c) != 2 || c[0].Key != c[1].Key || c[1].Key != "ts:"+v.InFlight.ID {
			t.Fatalf("the repeat must carry the same key: %+v", c)
		}
	})

	t.Run("the agent finished while creator was down", func(t *testing.T) {
		s := newSwapRig(t)
		v, _ := s.set(t, "user:7", "k1", "NewBot", newToken)
		_ = s.swapRunner(t, s.ag).Tick(ctx)
		s.report(t, "ts:"+v.InFlight.ID, "done", "succeeded", "")
		// creatord restarts, many minutes later
		s.now = s.now.Add(40 * time.Minute)
		_ = s.swapRunner(t, s.ag).Tick(ctx)
		if state, _, _ := s.swapState(t); state != "done" || s.username(t) != "NewBot" {
			t.Fatalf("state=%s username=%s", state, s.username(t))
		}
	})

	t.Run("the report was overwritten by a later upgrade; the agent says already current", func(t *testing.T) {
		s := newSwapRig(t)
		s.ag.reply = agentv1.UpgradeReply{AlreadyCurrent: true, Outcome: agentv1.UpgradeSucceeded}
		_, _ = s.set(t, "user:7", "k1", "NewBot", newToken)
		_ = s.swapRunner(t, s.ag).Tick(ctx)
		if state, _, _ := s.swapState(t); state != "done" || s.username(t) != "NewBot" {
			t.Fatalf("state=%s username=%s", state, s.username(t))
		}
	})

	t.Run("the report is missing but the agent knows the key when asked", func(t *testing.T) {
		s := newSwapRig(t)
		v, _ := s.set(t, "user:7", "k1", "NewBot", newToken)
		run := s.swapRunner(t, s.ag)
		_ = run.Tick(ctx)
		s.ag.status = &agentv1.UpgradeStatus{Key: "ts:" + v.InFlight.ID, Phase: agentv1.UpgradeDone, Outcome: agentv1.UpgradeRolledBack, Reason: "unhealthy"}
		s.now = s.now.Add(3 * time.Minute)
		_ = run.Tick(ctx)
		if state, reason, _ := s.swapState(t); state != "rolled_back" || reason != "unhealthy" {
			t.Fatalf("state=%s reason=%s", state, reason)
		}
	})
}

func TestSilenceIsNeverAVerdictButARemovalAndARefusalAre(t *testing.T) {
	ctx := context.Background()

	t.Run("silence", func(t *testing.T) {
		s := newSwapRig(t)
		_, _ = s.set(t, "user:7", "k1", "NewBot", newToken)
		run := s.swapRunner(t, s.ag)
		for i := 0; i < 5; i++ {
			_ = run.Tick(ctx)
			s.now = s.now.Add(30 * time.Minute)
		}
		if state, _, erased := s.swapState(t); state != "swapping" || erased {
			t.Fatalf("a silent agent ended the change: %s", state)
		}
		if len(s.ag.sent()) < 3 {
			t.Fatal("the command was not kept being sent")
		}
	})

	t.Run("a transport failure is retried, not recorded as a refusal", func(t *testing.T) {
		s := newSwapRig(t)
		_, _ = s.set(t, "user:7", "k1", "NewBot", newToken)
		s.ag.err = errorsv1.New(errorsv1.CodeUnavailable, "no responders")
		_ = s.swapRunner(t, s.ag).Tick(ctx)
		if state, _, _ := s.swapState(t); state != "swapping" {
			t.Fatalf("state = %s", state)
		}
	})

	t.Run("a definitive refusal ends it, nothing was changed", func(t *testing.T) {
		s := newSwapRig(t)
		_, _ = s.set(t, "user:7", "k1", "NewBot", newToken)
		s.ag.err = errorsv1.New(errorsv1.CodeFailedPrecondition, "no").WithReason(agentv1.ReasonImageNotAllowed)
		_ = s.swapRunner(t, s.ag).Tick(ctx)
		state, reason, erased := s.swapState(t)
		if state != "failed" || reason != tokenswap.ReasonRefused || !erased {
			t.Fatalf("state=%s reason=%s erased=%v", state, reason, erased)
		}
		if st := s.storedSettings(t); st["bot_token"] != oldToken || s.username(t) != "MyFilesBot" {
			t.Fatal("a refused change altered what is stored")
		}
	})

	t.Run("another change at the agent is waited for", func(t *testing.T) {
		s := newSwapRig(t)
		_, _ = s.set(t, "user:7", "k1", "NewBot", newToken)
		s.ag.err = errorsv1.New(errorsv1.CodeFailedPrecondition, "busy").WithReason(agentv1.ReasonUpgradeInProgress)
		_ = s.swapRunner(t, s.ag).Tick(ctx)
		if state, _, _ := s.swapState(t); state != "swapping" {
			t.Fatalf("state = %s", state)
		}
	})

	t.Run("the instance was removed", func(t *testing.T) {
		s := newSwapRig(t)
		_, _ = s.set(t, "user:7", "k1", "NewBot", newToken)
		if _, err := s.store.Pool().Exec(ctx, `update instances set desired = 'removed' where id = $1`, s.inst); err != nil {
			t.Fatal(err)
		}
		_ = s.swapRunner(t, s.ag).Tick(ctx)
		if state, reason, erased := s.swapState(t); state != "failed" || reason != tokenswap.ReasonInstanceGone || !erased {
			t.Fatalf("state=%s reason=%s erased=%v", state, reason, erased)
		}
		if len(s.ag.sent()) != 0 {
			t.Fatal("a command was sent for a removed instance")
		}
	})
}

// The token is a secret: it is in no log line, no error, no reply, and in the
// database only sealed, and only while the change runs.
func TestTheTokenIsNowhereItMustNotBe(t *testing.T) {
	s := newSwapRig(t)
	ctx := context.Background()
	var logs bytes.Buffer
	lg := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	run, err := tokenswap.New(s.store, s.ag, func() time.Time { return s.now }, tokenswap.Config{}, lg)
	if err != nil {
		t.Fatal(err)
	}

	var seen []string
	note := func(label string, v any, err error) {
		if v != nil {
			b, _ := json.Marshal(v)
			seen = append(seen, label+": "+string(b))
		}
		if err != nil {
			seen = append(seen, label+" error: "+err.Error())
		}
	}
	_, err = s.set(t, "user:99", "k0", "NewBot", newToken)
	note("not owner", nil, err)
	_, err = s.set(t, "user:7", "kbad", "TakenX", "bad")
	note("bad token", nil, err)
	v, err := s.set(t, "user:7", "k1", "NewBot", newToken)
	note("set", v, err)
	_, err = s.set(t, "user:7", "k2", "Other", thirdTok)
	note("second", nil, err)
	q, err := s.api.InstanceToken(ctx, creatorv1.InstanceRequest{Caller: s.hub, User: "user:7", Instance: s.inst})
	note("query", q, err)
	_ = run.Tick(ctx)

	// While it runs: the sealed bytes do not contain the token.
	var row string
	if err := s.store.Pool().QueryRow(ctx, `select row_to_json(t)::text from token_swaps t`).Scan(&row); err != nil {
		t.Fatal(err)
	}
	seen = append(seen, "row: "+row)

	s.report(t, "ts:"+v.InFlight.ID, "done", "rolled_back", "unhealthy")
	_ = run.Tick(ctx)
	// After it: not even sealed.
	var after string
	if err := s.store.Pool().QueryRow(ctx, `select row_to_json(t)::text from token_swaps t`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(after, `"new_settings_enc":"\\x`) || !strings.Contains(after, `"new_settings_enc":null`) {
		t.Fatalf("a finished change keeps the sealed token: %s", after)
	}
	seen = append(seen, "row after: "+after)
	var pur string
	if err := s.store.Pool().QueryRow(ctx, `select row_to_json(p)::text from purchases p where instance_id = $1`, s.inst).Scan(&pur); err != nil {
		t.Fatal(err)
	}
	seen = append(seen, "purchase: "+pur, "logs: "+logs.String())

	for _, text := range seen {
		for _, secret := range []string{newToken, thirdTok, strings.SplitN(newToken, ":", 2)[1]} {
			if strings.Contains(text, secret) {
				t.Fatalf("the token reached: %.200s", text)
			}
		}
	}
	// The agent got it (that is its job) and nothing else in the process kept it:
	// the command is the only place it travelled.
	if c := s.ag.sent(); len(c) != 1 || !strings.Contains(c[0].Settings, newToken) {
		t.Fatalf("calls: %+v", c)
	}
	_ = errors.New
}
