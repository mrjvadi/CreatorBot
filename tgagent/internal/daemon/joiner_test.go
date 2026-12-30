package daemon

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"

	"github.com/mrjvadi/tgagent/internal/accounts"
	"github.com/mrjvadi/tgagent/internal/agent"
	"github.com/mrjvadi/tgagent/internal/audit"
	"github.com/mrjvadi/tgagent/internal/guard"
	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/policy"
	"github.com/mrjvadi/tgagent/internal/tags"
)

const (
	secretHash = "SECRETINVITEHASHabc123"
	secretLink = "https://t.me/+" + secretHash
	chatRaw    = int64(555)
	chatID     = int64(-1000000000555)
)

// joinRPC is one account's fake Telegram. Only what joining touches.
type joinRPC struct {
	agent.RPC
	w    *world
	name string
}

type world struct {
	mu        sync.Mutex
	exports   int
	revoked   []string
	imported  []string
	rights    tg.ChannelParticipantClass // what the inviter is in the chat
	importErr func(n int) error          // n-th import (1-based) -> error
	onExport  func()
	connects  map[string]int
}

func (r *joinRPC) MessagesGetDialogs(context.Context, *tg.MessagesGetDialogsRequest) (tg.MessagesDialogsClass, error) {
	return &tg.MessagesDialogs{Chats: []tg.ChatClass{&tg.Channel{ID: chatRaw, AccessHash: 7, Title: "Our Group"}}}, nil
}
func (r *joinRPC) ChannelsGetParticipant(context.Context, *tg.ChannelsGetParticipantRequest) (*tg.ChannelsChannelParticipant, error) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	return &tg.ChannelsChannelParticipant{Participant: r.w.rights}, nil
}
func (r *joinRPC) MessagesExportChatInvite(_ context.Context, q *tg.MessagesExportChatInviteRequest) (tg.ExportedChatInviteClass, error) {
	r.w.mu.Lock()
	r.w.exports++
	hook := r.w.onExport
	r.w.mu.Unlock()
	if q.UsageLimit != 1 || q.RequestNeeded || q.ExpireDate == 0 || int64(q.ExpireDate) > time.Now().Add(time.Hour).Unix() {
		return nil, fmt.Errorf("bad export request %+v", q)
	}
	if hook != nil {
		hook()
	}
	return &tg.ChatInviteExported{Link: secretLink}, nil
}
func (r *joinRPC) MessagesEditExportedChatInvite(_ context.Context, q *tg.MessagesEditExportedChatInviteRequest) (tg.MessagesExportedChatInviteClass, error) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	if q.Revoked {
		r.w.revoked = append(r.w.revoked, q.Link)
	}
	return &tg.MessagesExportedChatInvite{}, nil
}
func (r *joinRPC) MessagesImportChatInvite(_ context.Context, hash string) (tg.MessagesChatInviteJoinResultClass, error) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.imported = append(r.w.imported, r.name+":"+hash)
	if r.w.importErr != nil {
		if err := r.w.importErr(len(r.w.imported)); err != nil {
			return nil, err
		}
	}
	return &tg.MessagesChatInviteJoinResultOk{Updates: &tg.Updates{}}, nil
}

type jenv struct {
	t     *testing.T
	d     *Daemon
	store accounts.Store
	w     *world
	logs  *logBuf
	now   time.Time
	mu    sync.Mutex
}

func (j *jenv) clock() time.Time { j.mu.Lock(); defer j.mu.Unlock(); return j.now }
func (j *jenv) advance(d time.Duration) {
	j.mu.Lock()
	j.now = j.now.Add(d)
	j.mu.Unlock()
}

func newJEnv(t *testing.T) *jenv {
	t.Helper()
	j := &jenv{t: t, logs: &logBuf{}, now: time.Unix(1_800_000_000, 0),
		w: &world{rights: &tg.ChannelParticipantCreator{}, connects: map[string]int{}}}
	j.store = accounts.Store{Root: home.Home{Dir: t.TempDir() + "/data"}}
	if err := j.store.Ensure(); err != nil {
		t.Fatal(err)
	}
	j.d = j.newDaemon()
	return j
}

// newDaemon builds a daemon on the same data directory (a restart).
func (j *jenv) newDaemon() *Daemon {
	log := slog.New(slog.NewTextHandler(j.logs, nil))
	var d *Daemon
	d = New(Config{Store: j.store, Master: master, Idle: time.Hour, Now: j.clock, Log: log,
		Connector: func(_ context.Context, name string, h home.Home) (*Conn, error) {
			j.w.mu.Lock()
			j.w.connects[name]++
			j.w.mu.Unlock()
			g := guard.New(time.Minute)
			g.Sleep = func(context.Context, time.Duration) error { return nil }
			a := agent.New(agent.Config{RPC: &joinRPC{w: j.w, name: name}, Self: agent.SelfInfo{ID: 1000 + int64(len(name)), Username: name},
				PolicyFn: d.PolicyFn(h), Home: h, Guard: g, Recipients: guard.NewRecipients(h, 10), Audit: audit.New(h)})
			return &Conn{Agent: a, Close: func() {}, LogOut: func(context.Context) error { return nil }}, nil
		}})
	return d
}

func (j *jenv) account(name string) {
	j.t.Helper()
	h, err := j.store.Create(name)
	if err != nil {
		j.t.Fatal(err)
	}
	os.WriteFile(h.Path("session.enc"), []byte("sealed"), 0o600)
}

func (j *jenv) tag(name, inviter string) tgagentv1.TagInfo {
	j.t.Helper()
	rep, e := j.d.adminTagSave(context.Background(), tgagentv1.TagSaveRequest{Admin: panelAdmin(), Name: name,
		Groups: []tgagentv1.TagGroup{{ChatID: chatID, Title: "G", Inviter: inviter}}})
	if e != nil {
		j.t.Fatal(e)
	}
	return rep.Tag
}

func (j *jenv) assign(tag string, accts ...string) {
	j.t.Helper()
	if _, e := j.d.adminAccountTags(context.Background(), tgagentv1.AccountTagsRequest{Admin: panelAdmin(), Accounts: accts, Add: []string{tag}}); e != nil {
		j.t.Fatal(e)
	}
}

func (j *jenv) status(tagID, account string) tgagentv1.JoinState {
	j.t.Helper()
	rep, e := j.d.adminTags(context.Background(), tgagentv1.TagsRequest{Admin: panelAdmin()})
	if e != nil {
		j.t.Fatal(e)
	}
	for _, t := range rep.Tags {
		if t.ID == tagID {
			for _, g := range t.Groups {
				for _, m := range g.Members {
					if m.Account == account {
						return m
					}
				}
			}
		}
	}
	j.t.Fatalf("no status for %s", account)
	return tgagentv1.JoinState{}
}

func (j *jenv) step() bool { return j.d.Joiner().Step(context.Background()) }

func (j *jenv) totalConnects() int {
	j.w.mu.Lock()
	defer j.w.mu.Unlock()
	n := 0
	for _, c := range j.w.connects {
		n += c
	}
	return n
}

func TestJoinerJoinsAtMostOnePerMinuteAndRevokesEveryLink(t *testing.T) {
	j := newJEnv(t)
	j.account("boss")
	j.account("a")
	j.account("b")
	tg := j.tag("team", "boss")
	j.assign(tg.ID, "boss", "a", "b")
	if s := j.status(tg.ID, "a"); s.Status != tgagentv1.JoinStatusQueued {
		t.Fatalf("%+v", s)
	}
	if s := j.status(tg.ID, "boss"); s.Status != tgagentv1.JoinStatusInviter {
		t.Fatalf("the inviter is in by definition: %+v", s)
	}
	if !j.step() {
		t.Fatal("first join did not run")
	}
	if j.step() {
		t.Fatal("a second join ran at once")
	}
	j.advance(59 * time.Second)
	if j.step() {
		t.Fatal("ran before 60s")
	}
	j.advance(2 * time.Second)
	if !j.step() {
		t.Fatal("did not run after 60s")
	}
	j.advance(10 * time.Minute)
	if j.step() {
		t.Fatal("nothing is queued any more")
	}
	if j.status(tg.ID, "a").Status != tgagentv1.JoinStatusJoined || j.status(tg.ID, "b").Status != tgagentv1.JoinStatusJoined {
		t.Fatal("both must be joined")
	}
	w := j.w
	if len(w.imported) != 2 || w.imported[0] != "a:"+secretHash || w.imported[1] != "b:"+secretHash {
		t.Fatalf("imports: %v", w.imported)
	}
	if len(w.revoked) != 2 || w.revoked[0] != secretLink {
		t.Fatalf("every link must be revoked: %v", w.revoked)
	}
	// Policy: "a" has the default (Saved Messages only) and still joined (explicit panel config),
	// but that did not widen what callers can do.
	pol := j.d.PolicyFn(mustHome(j, "a"))()
	if err := pol.AllowWrite(policyTarget(chatID)); err != nil {
		t.Fatalf("the group is part of the tag's effective write_allow (G1): %v", err)
	}
	// Audit names the operator who configured it; never the link.
	ah, _ := os.ReadFile(mustHome(j, "a").Path("audit.log"))
	if !strings.Contains(string(ah), `"tool":"tag_join"`) || !strings.Contains(string(ah), `"actor":4242`) {
		t.Fatalf("%s", ah)
	}
	bh, _ := os.ReadFile(mustHome(j, "boss").Path("audit.log"))
	if !strings.Contains(string(bh), "tag_invite_revoke") {
		t.Fatalf("%s", bh)
	}
	assertNoSecret(t, j)
}

func TestJoinerDoesNothingWhenNothingIsQueued(t *testing.T) {
	j := newJEnv(t)
	j.account("boss")
	j.account("a")
	// No tags at all, then a tag without groups, then everything joined.
	if j.step() || j.totalConnects() != 0 {
		t.Fatal("idle step did something")
	}
	tg, _ := j.d.adminTagSave(context.Background(), tgagentv1.TagSaveRequest{Admin: panelAdmin(), Name: "plain"})
	j.assign(tg.Tag.ID, "a")
	if d, ok := j.d.Joiner().nextDelay(); ok {
		t.Fatalf("nothing queued but a timer is wanted: %v", d)
	}
	if j.step() || j.totalConnects() != 0 {
		t.Fatal("a tag without groups caused work")
	}
}

func TestJoinerAlreadyMemberIsSuccess(t *testing.T) {
	j := newJEnv(t)
	j.account("boss")
	j.account("a")
	j.w.importErr = func(int) error { return tgerr.New(400, "USER_ALREADY_PARTICIPANT") }
	tg := j.tag("t", "boss")
	j.assign(tg.ID, "a")
	j.step()
	if s := j.status(tg.ID, "a"); s.Status != tgagentv1.JoinStatusJoined || s.Reason != "" {
		t.Fatalf("%+v", s)
	}
	if len(j.w.revoked) != 1 {
		t.Fatal("the link must be revoked")
	}
}

func TestJoinerRefusesAnInviterWhoIsNotAdminBeforeAnyLink(t *testing.T) {
	for name, tc := range map[string]struct {
		rights tg.ChannelParticipantClass
		reason string
	}{
		"plain member":   {&tg.ChannelParticipant{}, tgagentv1.JoinReasonInviterNotAdmin},
		"admin no right": {&tg.ChannelParticipantAdmin{AdminRights: tg.ChatAdminRights{PostMessages: true}}, tgagentv1.JoinReasonInviterNoInvite},
	} {
		t.Run(name, func(t *testing.T) {
			j := newJEnv(t)
			j.account("boss")
			j.account("a")
			j.w.rights = tc.rights
			tg := j.tag("t", "boss")
			j.assign(tg.ID, "a")
			j.step()
			s := j.status(tg.ID, "a")
			if s.Status != tgagentv1.JoinStatusFailed || s.Reason != tc.reason {
				t.Fatalf("%+v", s)
			}
			if j.w.exports != 0 || len(j.w.imported) != 0 {
				t.Fatal("a link was made by someone who may not invite")
			}
			// A permanent reason is not retried by itself.
			j.advance(time.Hour)
			if j.step() {
				t.Fatal("retried on its own")
			}
			// Admin fixed: the operator's retry works.
			j.w.rights = &tg2Admin
			if n := j.d.Joiner().Retry(tg2ID(j, "t"), 0, "", 77); n != 1 {
				t.Fatalf("requeued %d", n)
			}
			if !j.step() || j.status(tg2ID(j, "t"), "a").Status != tgagentv1.JoinStatusJoined {
				t.Fatal("retry did not join")
			}
		})
	}
}

var tg2Admin = tg.ChannelParticipantAdmin{AdminRights: tg.ChatAdminRights{InviteUsers: true}}

func tg2ID(j *jenv, name string) string {
	rep, _ := j.d.adminTags(context.Background(), tgagentv1.TagsRequest{Admin: panelAdmin()})
	for _, t := range rep.Tags {
		if t.Name == name {
			return t.ID
		}
	}
	return ""
}

func TestJoinerInviterMissingOrLoggedOut(t *testing.T) {
	j := newJEnv(t)
	j.account("boss")
	j.account("a")
	tg := j.tag("t", "boss")
	j.assign(tg.ID, "a")
	os.Remove(mustHome(j, "boss").Path("session.enc"))
	j.step()
	if s := j.status(tg.ID, "a"); s.Status != tgagentv1.JoinStatusFailed || s.Reason != tgagentv1.JoinReasonInviterNotLoggedIn {
		t.Fatalf("%+v", s)
	}
	if j.totalConnects() != 0 {
		t.Fatal("connected although the inviter has no session")
	}
	j.d.Joiner().Retry(tg.ID, 0, "a", 1)
	j.advance(time.Hour)
	j.store.Remove("boss")
	j.step()
	if s := j.status(tg.ID, "a"); s.Reason != tgagentv1.JoinReasonInviterMissing {
		t.Fatalf("%+v", s)
	}
}

func TestJoinerFloodWaitIsRescheduledNotSleptAndDoesNotCountAsAnAttempt(t *testing.T) {
	j := newJEnv(t)
	j.account("boss")
	j.account("a")
	j.account("b")
	j.w.importErr = func(n int) error {
		if n == 1 {
			return tgerr.New(420, "FLOOD_WAIT_300")
		}
		return nil
	}
	tg := j.tag("t", "boss")
	j.assign(tg.ID, "a", "b")
	start := time.Now()
	j.step()
	if time.Since(start) > 2*time.Second {
		t.Fatal("slept through the flood wait")
	}
	s := j.status(tg.ID, "a")
	if s.Status != tgagentv1.JoinStatusQueued || s.Reason != tgagentv1.JoinReasonFloodWait || s.Attempts != 0 || s.NextAttemptAt == nil {
		t.Fatalf("%+v", s)
	}
	// While the flood lasts nobody is attempted, not even the other account.
	j.advance(120 * time.Second)
	if j.step() {
		t.Fatal("joined during a FLOOD_WAIT")
	}
	j.advance(190 * time.Second) // 310s total
	if !j.step() {
		t.Fatal("did not resume after the wait")
	}
	j.advance(61 * time.Second)
	j.step()
	if j.status(tg.ID, "a").Status != tgagentv1.JoinStatusJoined || j.status(tg.ID, "b").Status != tgagentv1.JoinStatusJoined {
		t.Fatalf("%+v %+v", j.status(tg.ID, "a"), j.status(tg.ID, "b"))
	}
	if len(j.w.revoked) != len(j.w.imported) {
		t.Fatalf("revoked %d imported %d", len(j.w.revoked), len(j.w.imported))
	}
}

func TestJoinerThreeFailuresThenFailedThenRetry(t *testing.T) {
	j := newJEnv(t)
	j.account("boss")
	j.account("a")
	j.w.importErr = func(int) error { return tgerr.New(500, "INTERNAL") }
	tg := j.tag("t", "boss")
	j.assign(tg.ID, "a")
	var waits []time.Duration
	for i := 1; i <= 3; i++ {
		if !j.step() {
			t.Fatalf("attempt %d did not run", i)
		}
		s := j.status(tg.ID, "a")
		if i < 3 {
			if s.Status != tgagentv1.JoinStatusQueued || s.Attempts != i || s.Reason != tgagentv1.JoinReasonJoinFailed || s.NextAttemptAt == nil {
				t.Fatalf("after %d: %+v", i, s)
			}
			nt, _ := time.Parse(time.RFC3339, *s.NextAttemptAt)
			waits = append(waits, nt.Sub(j.clock()))
			// Before the delay nothing runs; after it, the next attempt.
			j.advance(nt.Sub(j.clock()) - time.Second)
			if j.step() {
				t.Fatalf("attempt %d came early", i+1)
			}
			j.advance(2 * time.Second)
		} else if s.Status != tgagentv1.JoinStatusFailed || s.Reason != tgagentv1.JoinReasonJoinFailed || s.Attempts != 3 {
			t.Fatalf("final: %+v", s)
		}
	}
	if !(waits[1] > waits[0]) {
		t.Fatalf("the delay must grow: %v", waits)
	}
	j.advance(24 * time.Hour)
	if j.step() {
		t.Fatal("a failed join must not run again by itself")
	}
	if len(j.w.revoked) != 3 || len(j.w.imported) != 3 {
		t.Fatalf("every attempt's link must be revoked: %d/%d", len(j.w.revoked), len(j.w.imported))
	}
	j.w.importErr = nil
	if n := j.d.Joiner().Retry(tg.ID, chatID, "a", 9); n != 1 {
		t.Fatal(n)
	}
	if s := j.status(tg.ID, "a"); s.Status != tgagentv1.JoinStatusQueued || s.Attempts != 0 {
		t.Fatalf("%+v", s)
	}
	if !j.step() || j.status(tg.ID, "a").Status != tgagentv1.JoinStatusJoined {
		t.Fatal("retry did not succeed")
	}
	// Retry over the admin handler: nothing failed any more, zero requeued, no error.
	rep, e := j.d.adminJoinRetry(context.Background(), tgagentv1.JoinRetryRequest{Admin: panelAdmin(), TagID: tg.ID})
	if e != nil || rep.Requeued != 0 {
		t.Fatalf("%+v %v", rep, e)
	}
	assertNoSecret(t, j)
}

func TestJoinerResumesAfterARestartAndKeepsThePace(t *testing.T) {
	j := newJEnv(t)
	j.account("boss")
	j.account("a")
	j.account("b")
	tg := j.tag("t", "boss")
	j.assign(tg.ID, "a", "b")
	j.step() // a joins
	// The daemon restarts: a fresh Daemon on the same directory.
	j.d.Close()
	j.d = j.newDaemon()
	j.d.Joiner().Reconcile(0)
	if s := j.status(tg.ID, "a"); s.Status != tgagentv1.JoinStatusJoined {
		t.Fatalf("progress lost: %+v", s)
	}
	if s := j.status(tg.ID, "b"); s.Status != tgagentv1.JoinStatusQueued {
		t.Fatalf("%+v", s)
	}
	if j.step() {
		t.Fatal("a restart must not reset the 60s pace")
	}
	j.advance(61 * time.Second)
	if !j.step() || j.status(tg.ID, "b").Status != tgagentv1.JoinStatusJoined {
		t.Fatalf("did not resume: %+v | logs %s", j.status(tg.ID, "b"), j.logs.String())
	}
	if len(j.w.imported) != 2 {
		t.Fatalf("a joined account must not be joined again: %v", j.w.imported)
	}
}

func TestJoinerLoopRunsOnItsOwnWithAnInjectedTimer(t *testing.T) {
	j := newJEnv(t)
	j.account("boss")
	j.account("a")
	jn := j.d.Joiner()
	fired := make(chan time.Time, 1)
	var timers int
	var tm sync.Mutex
	jn.NewTimer = func(d time.Duration) (<-chan time.Time, func()) {
		tm.Lock()
		timers++
		tm.Unlock()
		return fired, func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { jn.Run(ctx); close(done) }()
	time.Sleep(50 * time.Millisecond)
	tm.Lock()
	if timers != 0 {
		t.Fatalf("an idle joiner armed a timer")
	}
	tm.Unlock()
	tg := j.tag("t", "boss")
	j.assign(tg.ID, "a") // wakes the loop, which joins at once
	deadline := time.Now().Add(5 * time.Second)
	for j.status(tg.ID, "a").Status != tgagentv1.JoinStatusJoined {
		if time.Now().After(deadline) {
			t.Fatal("the loop did not join")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
}

func TestRemovingTagAccountOrGroupCancelsQueuedJoins(t *testing.T) {
	setup := func() (*jenv, string) {
		j := newJEnv(t)
		j.account("boss")
		j.account("a")
		j.account("b")
		tg := j.tag("t", "boss")
		j.assign(tg.ID, "a", "b")
		return j, tg.ID
	}
	queued := func(j *jenv) int {
		st, _ := tags.LoadJoins(j.store.Root)
		n := 0
		for _, e := range st.Entries {
			if e.Status == tgagentv1.JoinStatusQueued {
				n++
			}
		}
		return n
	}
	// tag removed from one account
	j, id := setup()
	if queued(j) != 2 {
		t.Fatal(queued(j))
	}
	j.d.adminAccountTags(context.Background(), tgagentv1.AccountTagsRequest{Admin: panelAdmin(), Accounts: []string{"a"}, Remove: []string{id}})
	if queued(j) != 1 {
		t.Fatal("removing the tag from an account must cancel its join")
	}
	// account removed
	j.d.adminRemove(context.Background(), tgagentv1.RemoveRequest{Admin: panelAdmin(), Name: "b", Confirm: "b", LocalOnly: true})
	if queued(j) != 0 || j.step() {
		t.Fatal("removing an account must cancel its join")
	}
	// tag deleted
	j, id = setup()
	rep, _ := j.d.adminTags(context.Background(), tgagentv1.TagsRequest{Admin: panelAdmin()})
	if _, e := j.d.adminTagDelete(context.Background(), tgagentv1.TagDeleteRequest{Admin: panelAdmin(), ID: id, Version: rep.Tags[0].Version}); e != nil {
		t.Fatal(e)
	}
	if queued(j) != 0 || j.step() || j.totalConnects() != 0 {
		t.Fatal("deleting the tag must cancel everything")
	}
	// group removed from the tag
	j, id = setup()
	rep, _ = j.d.adminTags(context.Background(), tgagentv1.TagsRequest{Admin: panelAdmin()})
	if _, e := j.d.adminTagSave(context.Background(), tgagentv1.TagSaveRequest{Admin: panelAdmin(), ID: id, Version: rep.Tags[0].Version, Name: "t"}); e != nil {
		t.Fatal(e)
	}
	if queued(j) != 0 || j.step() {
		t.Fatal("removing the group must cancel the joins")
	}
	// No automatic leaving (G6): nothing in the fake saw a leave, and nothing exists to call.
}

func TestATagRemovedWhileTheLinkIsBeingMadeNeverJoins(t *testing.T) {
	j := newJEnv(t)
	j.account("boss")
	j.account("a")
	tg := j.tag("t", "boss")
	j.assign(tg.ID, "a")
	j.w.onExport = func() {
		// The operator removes the tag in the middle of the attempt.
		cfg, _ := accounts.LoadConfig(mustHome(j, "a"))
		cfg.Tags = nil
		accounts.SaveConfig(mustHome(j, "a"), cfg)
	}
	if !j.step() {
		t.Fatal("no attempt")
	}
	if len(j.w.imported) != 0 {
		t.Fatal("the account joined with a tag that was already removed")
	}
	if len(j.w.revoked) != 1 {
		t.Fatal("the link must still be revoked")
	}
	st, _ := tags.LoadJoins(j.store.Root)
	if len(st.Entries) != 0 {
		t.Fatalf("%+v", st.Entries)
	}
}

func TestChangingTheInviterRestartsFailedJoins(t *testing.T) {
	j := newJEnv(t)
	j.account("boss")
	j.account("boss2")
	j.account("a")
	j.w.rights = &tg.ChannelParticipant{}
	tg := j.tag("t", "boss")
	j.assign(tg.ID, "a")
	j.step()
	if j.status(tg.ID, "a").Status != tgagentv1.JoinStatusFailed {
		t.Fatal("setup")
	}
	j.w.rights = &tg2Admin
	if _, e := j.d.adminTagSave(context.Background(), tgagentv1.TagSaveRequest{Admin: panelAdmin(), ID: tg.ID, Version: tg.Version, Name: "t",
		Groups: []tgagentv1.TagGroup{{ChatID: chatID, Inviter: "boss2"}}}); e != nil {
		t.Fatal(e)
	}
	if s := j.status(tg.ID, "a"); s.Status != tgagentv1.JoinStatusQueued {
		t.Fatalf("%+v", s)
	}
	j.advance(time.Minute)
	if !j.step() || j.status(tg.ID, "a").Status != tgagentv1.JoinStatusJoined {
		t.Fatal("new inviter did not join the account")
	}
}

func TestInviteValueNeverPrints(t *testing.T) {
	j := newJEnv(t)
	j.account("boss")
	h := mustHome(j, "boss")
	a := agent.New(agent.Config{RPC: &joinRPC{w: j.w, name: "boss"}, Self: agent.SelfInfo{ID: 5}, Home: h, Guard: guard.New(time.Minute), Audit: audit.New(h)})
	inv, ie := a.CreateTagInvite(context.Background(), chatID, time.Hour)
	if ie != nil {
		t.Fatal(ie)
	}
	for _, s := range []string{fmt.Sprint(inv), fmt.Sprintf("%v %+v %#v %s", inv, inv, inv, inv), fmt.Sprintf("%v", *inv)} {
		if strings.Contains(s, secretHash) {
			t.Fatalf("the link leaked through formatting: %s", s)
		}
	}
}

func mustHome(j *jenv, name string) home.Home {
	h, err := j.store.Home(name)
	if err != nil {
		j.t.Fatal(err)
	}
	return h
}

// assertNoSecret scans every byte the daemon wrote or logged, and every reply
// shape the panel can ask for, for the invite link and its hash.
func assertNoSecret(t *testing.T, j *jenv) {
	t.Helper()
	var all strings.Builder
	all.WriteString(j.logs.String())
	_ = filepath.WalkDir(j.store.Root.Dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := os.ReadFile(p)
			all.Write(b)
		}
		return nil
	})
	rep, _ := j.d.adminTags(context.Background(), tgagentv1.TagsRequest{Admin: panelAdmin()})
	all.WriteString(fmt.Sprintf("%+v", rep))
	for _, n := range []string{"boss", "a", "b"} {
		if j.store.Exists(n) {
			if s, e := j.d.adminAccount(context.Background(), tgagentv1.AccountRequest{Admin: panelAdmin(), Name: n}); e == nil {
				all.WriteString(fmt.Sprintf("%+v", s))
			}
			if s, e := j.d.adminAuditPage(context.Background(), tgagentv1.AuditRequest{Admin: panelAdmin(), Name: n}); e == nil {
				all.WriteString(fmt.Sprintf("%+v", s))
			}
		}
	}
	if strings.Contains(all.String(), secretHash) || strings.Contains(all.String(), "t.me/+") {
		t.Fatal("the invite link or its hash appears in a log, audit line, reply or file")
	}
}

func policyTarget(id int64) policy.Target { return policy.Target{Kind: policy.KindChannel, ID: id} }
