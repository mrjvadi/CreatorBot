package tonwatch

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/store"
)

const (
	memoA = "TP-3f2b8c1e-5d4a-4e6f-9a7b-0c1d2e3f4a5b"
	memoB = "TP-11111111-2222-4333-8444-555555555555"
)

var deposit = Address{Workchain: 0, Hash: [32]byte{1, 2, 3, 4, 5, 6, 7, 8, 9}}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// ── fake ledger and approver ───────────────────────────────────────────────

type memLedger struct {
	mu       sync.Mutex
	cursor   map[string]Cursor
	deposits map[string]Deposit
	topups   map[string]store.Topup // by memo
	credited map[int64]int          // wallet credits per top-up id
	failSave bool
}

func newLedger() *memLedger {
	return &memLedger{cursor: map[string]Cursor{}, deposits: map[string]Deposit{}, topups: map[string]store.Topup{}, credited: map[int64]int{}}
}

func (l *memLedger) add(id int64, memo string, minor int64, age time.Duration) {
	l.topups[memo] = store.Topup{ID: id, User: "user:1", Amount: moneyv1.MustPositive(moneyv1.AssetTON, minor),
		Method: "ton", Memo: memo, State: store.TopupPending, CreatedAt: time.Now().Add(-age)}
}
func (l *memLedger) Cursor(_ context.Context, a string) (Cursor, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cursor[a], nil
}
func (l *memLedger) SetCursor(_ context.Context, a string, c Cursor) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failSave {
		return fmt.Errorf("db down")
	}
	l.cursor[a] = c
	return nil
}
func (l *memLedger) RecordDeposit(_ context.Context, d Deposit) (Deposit, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if old, ok := l.deposits[d.TxHash]; ok {
		return old, false, nil
	}
	if d.Outcome == OutcomeCredited || d.Outcome == OutcomePendingCredit {
		for _, o := range l.deposits {
			if o.TopupID == d.TopupID && (o.Outcome == OutcomeCredited || o.Outcome == OutcomePendingCredit) {
				return Deposit{}, false, store.ErrConflict
			}
		}
	}
	l.deposits[d.TxHash] = d
	return d, true, nil
}
func (l *memLedger) ResolveDeposit(_ context.Context, h, outcome, detail string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	d := l.deposits[h]
	if d.Outcome == OutcomePendingCredit {
		d.Outcome, d.Detail = outcome, detail
		l.deposits[h] = d
	}
	return nil
}
func (l *memLedger) TopupByMemo(_ context.Context, memo string) (store.Topup, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	t, ok := l.topups[memo]
	if !ok {
		return store.Topup{}, store.ErrNotFound
	}
	return t, nil
}
func (l *memLedger) PendingCredits(context.Context) ([]Deposit, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Deposit
	for _, d := range l.deposits {
		if d.Outcome == OutcomePendingCredit {
			out = append(out, d)
		}
	}
	return out, nil
}
func (l *memLedger) TopupByID(_ context.Context, id int64) (store.Topup, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, t := range l.topups {
		if t.ID == id {
			return t, nil
		}
	}
	return store.Topup{}, store.ErrNotFound
}
func (l *memLedger) AnnotateTopup(_ context.Context, id int64, note string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for m, t := range l.topups {
		if t.ID == id && t.State == store.TopupPending {
			t.Note = note
			l.topups[m] = t
		}
	}
	return nil
}

// approver is the shared approval path in miniature: credit once per top-up
// (the wallet's key), then mark approved.
type approver struct {
	l          *memLedger
	failFirst  int
	crashAfter bool // credit, then fail before the decision is stored
}

func (a *approver) ApproveTopup(_ context.Context, id int64, by, note string) (store.Topup, error) {
	a.l.mu.Lock()
	defer a.l.mu.Unlock()
	for m, t := range a.l.topups {
		if t.ID != id {
			continue
		}
		if t.State != store.TopupPending {
			return t, ErrDecided
		}
		if a.failFirst > 0 {
			a.failFirst--
			return store.Topup{}, fmt.Errorf("wallet unavailable")
		}
		a.l.credited[id] = 1 // keyed: crediting again is a replay, not a second credit
		if a.crashAfter {
			a.crashAfter = false
			return store.Topup{}, fmt.Errorf("crashed before the decision")
		}
		t.State, t.DecidedBy, t.Note = store.TopupApproved, by, note
		a.l.topups[m] = t
		return t, nil
	}
	return store.Topup{}, store.ErrNotFound
}

// ── fake TON API ───────────────────────────────────────────────────────────

type fakeChain struct {
	mu     sync.Mutex
	txs    []map[string]any
	status []int // queued failures, popped per request
	hits   int
	lastQ  string
	key    string
}

func (f *fakeChain) send(lt int64, value int64, comment string, mut func(tx, in map[string]any)) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var raw [32]byte
	raw[0], raw[1] = byte(lt>>8), byte(lt)
	hash := hex.EncodeToString(raw[:])
	in := map[string]any{
		"source": "0:" + hex.EncodeToString(make([]byte, 31)) + "aa", "destination": deposit.Raw(),
		"value": strconv.FormatInt(value, 10), "bounced": false,
	}
	if comment != "" {
		in["message_content"] = map[string]any{"decoded": map[string]any{"type": "text_comment", "comment": comment}}
	}
	tx := map[string]any{
		"hash": base64.StdEncoding.EncodeToString(raw[:]), "lt": strconv.FormatInt(lt, 10),
		"now": time.Now().Add(-time.Hour).Unix(), "finality": "finalized",
		"description": map[string]any{"aborted": false, "compute_ph": map[string]any{"skipped": false, "success": true}},
		"in_msg":      in,
	}
	if mut != nil {
		mut(tx, in)
	}
	f.txs = append(f.txs, tx)
	return hash
}

func (f *fakeChain) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hits++
	f.lastQ = r.URL.RawQuery
	if f.key != "" && r.Header.Get("X-API-Key") != f.key {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if len(f.status) > 0 {
		s := f.status[0]
		f.status = f.status[1:]
		if s == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "7")
		}
		w.WriteHeader(s)
		_, _ = w.Write([]byte(`{"error":"nope"}`))
		return
	}
	start, _ := strconv.ParseInt(r.URL.Query().Get("start_lt"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	out := []map[string]any{}
	for _, t := range f.txs {
		lt, _ := strconv.ParseInt(t["lt"].(string), 10, 64)
		if lt >= start && (limit == 0 || len(out) < limit) {
			out = append(out, t)
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"transactions": out})
}

type rig struct {
	t     *testing.T
	chain *fakeChain
	srv   *httptest.Server
	l     *memLedger
	appr  *approver
}

func newRig(t *testing.T) *rig {
	ch := &fakeChain{}
	srv := httptest.NewServer(ch)
	t.Cleanup(srv.Close)
	l := newLedger()
	return &rig{t: t, chain: ch, srv: srv, l: l, appr: &approver{l: l}}
}

// watcher builds a fresh watcher on the same ledger: a restart.
func (r *rig) watcher() *Watcher {
	w, err := New(Config{Account: deposit, ConfirmAfter: 30 * time.Second},
		&Client{Base: r.srv.URL, HTTP: r.srv.Client()}, r.l, r.appr, time.Now, quiet())
	if err != nil {
		r.t.Fatal(err)
	}
	return w
}

func (r *rig) poll() {
	r.t.Helper()
	if err := r.watcher().Poll(context.Background()); err != nil {
		r.t.Fatalf("poll: %v", err)
	}
}

func (r *rig) outcome(hash string) string {
	r.l.mu.Lock()
	defer r.l.mu.Unlock()
	return r.l.deposits[hash].Outcome
}

const ton1 = int64(1_000_000_000)

func TestMatchCreditsTheRequestedAmountOnce(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, 2*ton1, time.Hour*2)
	h := r.chain.send(100, 2*ton1, memoA, nil)
	r.poll()
	if r.outcome(h) != OutcomeCredited || r.l.credited[7] != 1 || r.l.topups[memoA].State != store.TopupApproved {
		t.Fatalf("outcome %q credited %v state %q", r.outcome(h), r.l.credited, r.l.topups[memoA].State)
	}
	if by := r.l.topups[memoA].DecidedBy; by != By {
		t.Fatalf("decided by %q", by)
	}
	r.poll() // nothing new
	if r.chain.hits < 2 {
		t.Fatal("expected a second poll")
	}
}

func TestMemoIsCaseInsensitiveAndTrimmed(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, ton1, time.Hour*2)
	h := r.chain.send(100, ton1, "  tp3F2B8C1E-5D4A-4E6F-9A7B-0C1D2E3F4A5B \n", nil)
	r.poll()
	if r.outcome(h) != OutcomeCredited {
		t.Fatalf("outcome %q", r.outcome(h))
	}
}

func TestUnderpayIsNeverCreditedAndIsFlagged(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, 2*ton1, time.Hour*2)
	h := r.chain.send(100, ton1, memoA, nil)
	r.poll()
	tp := r.l.topups[memoA]
	if r.outcome(h) != OutcomeUnderpaid || r.l.credited[7] != 0 || tp.State != store.TopupPending {
		t.Fatalf("outcome %q credited %v state %q", r.outcome(h), r.l.credited, tp.State)
	}
	if tp.Note == "" {
		t.Fatal("the pending request should carry a note for the operator")
	}
	// A later, full payment still works: the underpayment did not poison it.
	h2 := r.chain.send(101, 2*ton1, memoA, nil)
	r.poll()
	if r.outcome(h2) != OutcomeCredited || r.l.credited[7] != 1 {
		t.Fatalf("outcome %q", r.outcome(h2))
	}
}

func TestOverpayCreditsOnlyTheRequestedAmount(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, 2*ton1, time.Hour*2)
	h := r.chain.send(100, 5*ton1, memoA, nil)
	r.poll()
	if r.outcome(h) != OutcomeCredited {
		t.Fatalf("outcome %q", r.outcome(h))
	}
	if d := r.l.deposits[h].Detail; d == "" || r.l.topups[memoA].Note == "" {
		t.Fatalf("the excess must be visible: detail %q note %q", d, r.l.topups[memoA].Note)
	}
}

func TestNoMemoAndUnknownMemoAreNeverCredited(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, ton1, time.Hour*2)
	none := r.chain.send(100, ton1, "", nil)
	words := r.chain.send(101, ton1, "thanks for the bot", nil)
	other := r.chain.send(102, ton1, memoB, nil) // well formed, no such top-up
	inside := r.chain.send(103, ton1, "pay "+memoA+" please", nil)
	r.poll()
	want := map[string]string{none: OutcomeNoMemo, words: OutcomeUnknownMemo, other: OutcomeUnknownMemo, inside: OutcomeUnknownMemo}
	for h, o := range want {
		if r.outcome(h) != o {
			t.Errorf("%s: outcome %q, want %q", h[:8], r.outcome(h), o)
		}
	}
	if len(r.l.credited) != 0 {
		t.Fatalf("credited %v", r.l.credited)
	}
}

func TestAlreadyDecidedRequestIsNotCredited(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, ton1, time.Hour*2)
	tp := r.l.topups[memoA]
	tp.State = store.TopupApproved
	r.l.topups[memoA] = tp
	rej := r.l.topups[memoA]
	_ = rej
	h := r.chain.send(100, ton1, memoA, nil)
	r.poll()
	if r.outcome(h) != OutcomeAlreadyDone || len(r.l.credited) != 0 {
		t.Fatalf("outcome %q credited %v", r.outcome(h), r.l.credited)
	}
}

func TestSecondPaymentForTheSameRequestIsNotCreditedTwice(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, ton1, time.Hour*2)
	a := r.chain.send(100, ton1, memoA, nil)
	b := r.chain.send(101, ton1, memoA, nil)
	r.poll()
	if r.outcome(a) != OutcomeCredited || r.outcome(b) != OutcomeAlreadyDone || r.l.credited[7] != 1 {
		t.Fatalf("a %q b %q credited %v", r.outcome(a), r.outcome(b), r.l.credited)
	}
}

func TestBouncedAbortedAndWrongDestinationAreNotCredited(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, ton1, time.Hour*2)
	bounced := r.chain.send(100, ton1, memoA, func(_, in map[string]any) { in["bounced"] = true })
	aborted := r.chain.send(101, ton1, memoA, func(tx, _ map[string]any) {
		tx["description"] = map[string]any{"aborted": true}
	})
	elsewhere := r.chain.send(102, ton1, memoA, func(_, in map[string]any) { in["destination"] = "0:" + hex.EncodeToString(make([]byte, 32)) })
	external := r.chain.send(103, ton1, memoA, func(_, in map[string]any) { in["source"] = nil })
	r.poll()
	if r.outcome(bounced) != OutcomeBounced || r.outcome(aborted) != OutcomeAborted {
		t.Fatalf("bounced %q aborted %q", r.outcome(bounced), r.outcome(aborted))
	}
	if r.outcome(elsewhere) != "" || r.outcome(external) != "" {
		t.Fatal("transactions that are not deposits to this account must leave no row")
	}
	if len(r.l.credited) != 0 {
		t.Fatalf("credited %v", r.l.credited)
	}
	// All four were read: the cursor is past them.
	if c := r.l.cursor[deposit.Raw()]; c.LT != 103 {
		t.Fatalf("cursor %+v", c)
	}
}

func TestATransferOlderThanTheRequestIsNotCredited(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, ton1, 0)               // created just now
	h := r.chain.send(100, ton1, memoA, nil) // sent an hour ago
	r.poll()
	if r.outcome(h) != OutcomePredates || len(r.l.credited) != 0 {
		t.Fatalf("outcome %q", r.outcome(h))
	}
}

func TestNonFinalTransactionsWaitAndBlockLaterOnes(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, ton1, time.Hour*2)
	r.l.add(8, memoB, ton1, time.Hour*2)
	first := r.chain.send(100, ton1, memoA, func(tx, _ map[string]any) {
		tx["finality"] = "confirmed"
		tx["now"] = time.Now().Add(-2 * time.Minute).Unix()
	})
	second := r.chain.send(101, ton1, memoB, nil)
	r.poll()
	if r.outcome(first) != "" || r.outcome(second) != "" || r.l.cursor[deposit.Raw()].LT != 0 {
		t.Fatal("nothing may be acted on behind a non-final transaction")
	}
	r.chain.mu.Lock()
	r.chain.txs[0]["finality"] = "finalized"
	r.chain.mu.Unlock()
	r.poll()
	if r.outcome(first) != OutcomeCredited || r.outcome(second) != OutcomeCredited {
		t.Fatalf("first %q second %q", r.outcome(first), r.outcome(second))
	}
}

func TestATooYoungTransactionWaitsForConfirmAfter(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, ton1, time.Hour*2)
	h := r.chain.send(100, ton1, memoA, func(tx, _ map[string]any) { tx["now"] = time.Now().Add(-5 * time.Second).Unix() })
	r.poll()
	if r.outcome(h) != "" {
		t.Fatal("a 5 second old transaction must wait for the 30 second confirmation delay")
	}
}

func TestAReplayAcrossRestartsCreditsOnce(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, ton1, time.Hour*2)
	h := r.chain.send(100, ton1, memoA, nil)
	r.poll()
	// Restart with the cursor intact.
	r.poll()
	// Restart having lost the cursor: the API replays the transaction and the
	// hash row stops it.
	r.l.cursor = map[string]Cursor{}
	r.poll()
	// ...even for a top-up the operator reopened by hand.
	tp := r.l.topups[memoA]
	tp.State = store.TopupPending
	r.l.topups[memoA] = tp
	r.l.cursor = map[string]Cursor{}
	r.poll()
	if r.outcome(h) != OutcomeCredited || r.l.credited[7] != 1 {
		t.Fatalf("outcome %q credited %v", r.outcome(h), r.l.credited)
	}
	if n := len(r.l.deposits); n != 1 {
		t.Fatalf("%d deposit rows", n)
	}
}

func TestACreditThatDiedHalfWayIsResumed(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, ton1, time.Hour*2)
	h := r.chain.send(100, ton1, memoA, nil)
	r.appr.crashAfter = true
	if err := r.watcher().Poll(context.Background()); err == nil {
		t.Fatal("the poll should report the failure")
	}
	if r.outcome(h) != OutcomePendingCredit || r.l.cursor[deposit.Raw()].LT != 0 {
		t.Fatalf("outcome %q cursor %+v", r.outcome(h), r.l.cursor)
	}
	r.poll() // restart: the wallet replays the keyed credit, then the decision is stored
	if r.outcome(h) != OutcomeCredited || r.l.credited[7] != 1 || r.l.topups[memoA].State != store.TopupApproved {
		t.Fatalf("outcome %q", r.outcome(h))
	}
}

func TestACreditTheWalletRefusedIsRetried(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, ton1, time.Hour*2)
	h := r.chain.send(100, ton1, memoA, nil)
	r.appr.failFirst = 1
	if err := r.watcher().Poll(context.Background()); err == nil {
		t.Fatal("want an error")
	}
	r.poll()
	if r.outcome(h) != OutcomeCredited {
		t.Fatalf("outcome %q", r.outcome(h))
	}
}

func TestCursorPersistsAndPagesAreWalked(t *testing.T) {
	r := newRig(t)
	for i := int64(1); i <= 5; i++ {
		r.chain.send(100+i, ton1, "", nil) // no memo: recorded, not credited
	}
	w := r.watcher()
	w.cfg.PageSize = 2
	if err := w.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c := r.l.cursor[deposit.Raw()]; c.LT != 105 || c.Hash == "" {
		t.Fatalf("cursor %+v", c)
	}
	if len(r.l.deposits) != 5 {
		t.Fatalf("%d rows", len(r.l.deposits))
	}
	r.chain.hits = 0
	r.poll()
	if r.chain.lastQ == "" || r.chain.hits != 1 {
		t.Fatalf("hits %d", r.chain.hits)
	}
	q, _ := parseQuery(r.chain.lastQ)
	if q["start_lt"] != "106" || q["sort"] != "asc" || q["account"] != deposit.Raw() {
		t.Fatalf("query %v", q)
	}
}

func TestAPIErrorsAreRetriedWithBackoff(t *testing.T) {
	r := newRig(t)
	r.l.add(7, memoA, ton1, time.Hour*2)
	h := r.chain.send(100, ton1, memoA, nil)
	r.chain.status = []int{500, 503, 429}

	w := r.watcher()
	w.cfg.PollEvery = time.Second
	var waits []time.Duration
	ctx, cancel := context.WithCancel(context.Background())
	w.sleep = func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		if len(waits) == 5 {
			cancel()
			return context.Canceled
		}
		return nil
	}
	w.Run(ctx)
	if len(waits) != 5 {
		t.Fatalf("waits %v", waits)
	}
	// 500 -> ~1s, 503 -> ~2s, 429 -> at least the 7s the server asked for,
	// then a good poll -> the normal interval.
	if waits[0] < time.Second || waits[0] > 1300*time.Millisecond ||
		waits[1] < 2*time.Second || waits[1] > 2500*time.Millisecond ||
		waits[2] < 7*time.Second ||
		waits[3] != time.Second {
		t.Fatalf("waits %v", waits)
	}
	if r.outcome(h) != OutcomeCredited {
		t.Fatalf("after recovery the deposit is credited, got %q", r.outcome(h))
	}
}

func TestBackoffIsCapped(t *testing.T) {
	for i := 1; i < 40; i++ {
		if d := Backoff(15*time.Second, 5*time.Minute, i); d > 6*time.Minute {
			t.Fatalf("failure %d waits %s", i, d)
		}
	}
}

func TestAPIKeyIsSentAndNeverInErrors(t *testing.T) {
	r := newRig(t)
	r.chain.key = "s3cret-key"
	c := &Client{Base: r.srv.URL, HTTP: r.srv.Client(), APIKey: "wrong-key"}
	_, err := c.Transactions(context.Background(), deposit, 1, 10)
	if err == nil || strings.Contains(err.Error(), "wrong-key") {
		t.Fatalf("err %v", err)
	}
	c.APIKey = "s3cret-key"
	if _, err := c.Transactions(context.Background(), deposit, 1, 10); err != nil {
		t.Fatal(err)
	}
}

func parseQuery(raw string) (map[string]string, error) {
	out := map[string]string{}
	vals, err := urlParse(raw)
	for k, v := range vals {
		out[k] = v[0]
	}
	return out, err
}
