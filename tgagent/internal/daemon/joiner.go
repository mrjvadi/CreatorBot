package daemon

import (
	"context"
	"strconv"
	"sync"
	"time"

	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"

	"github.com/mrjvadi/tgagent/internal/accounts"
	"github.com/mrjvadi/tgagent/internal/agent"
	"github.com/mrjvadi/tgagent/internal/audit"
	"github.com/mrjvadi/tgagent/internal/tags"
	"github.com/mrjvadi/tgagent/internal/vault"
)

// Joiner keeps the accounts of a tag in the tag's groups (TAGS.md G1-G7).
//
// State is the persisted queue (tag_joins.json): one entry per (tag, group,
// account) that is wanted. A wanted entry is queued until it is joined, or
// failed (with a stable reason) until an operator retries it. The loop does
// nothing at all while nothing is queued: no timer, no Telegram connection.
//
// One join attempt at most every Pace for the whole daemon. An attempt is: the
// inviter's account creates a one-use link that expires soon, the joining
// account imports it, the link is revoked (also when the join failed). The link
// lives in a *agent.TagInvite and nowhere else: not in a log, audit line, reply,
// error or file. Connections come from the same acquire/release path as calls,
// and no account lock is held across the Telegram round trips.
type Joiner struct {
	d  *Daemon
	mu sync.Mutex // guards tag_joins.json (load-modify-save); never held during an attempt

	// Tunables (tests change them).
	Pace        time.Duration   // minimum gap between two attempts, daemon-wide
	MaxAttempts int             // real failures before "failed"
	Backoff     []time.Duration // wait after the 1st, 2nd... failure
	MaxFloods   int             // FLOOD_WAIT reschedules before giving up
	LinkTTL     time.Duration   // invite link lifetime (at most one hour)
	AttemptTime time.Duration   // budget of one attempt

	// NewTimer is replaceable so tests need no real sleeping.
	NewTimer func(d time.Duration) (c <-chan time.Time, stop func())

	wake chan struct{}
}

func newJoiner(d *Daemon) *Joiner {
	return &Joiner{d: d, Pace: 60 * time.Second, MaxAttempts: 3, Backoff: []time.Duration{2 * time.Minute, 10 * time.Minute},
		MaxFloods: 5, LinkTTL: 10 * time.Minute, AttemptTime: 60 * time.Second,
		NewTimer: func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTimer(d)
			return t.C, func() { t.Stop() }
		},
		wake: make(chan struct{}, 1)}
}

// Joiner is the daemon's joiner (tests and main drive it).
func (d *Daemon) Joiner() *Joiner { return d.joiner }

// RunJoiner runs the join loop until ctx ends.
func (d *Daemon) RunJoiner(ctx context.Context) { d.joiner.Run(ctx) }

// Wake tells the loop that something changed.
func (j *Joiner) Wake() {
	select {
	case j.wake <- struct{}{}:
	default:
	}
}

func (j *Joiner) now() time.Time { return j.d.cfg.Now() }

func (j *Joiner) load() tags.Joins {
	st, err := tags.LoadJoins(j.d.cfg.Store.Root)
	if err != nil {
		j.d.cfg.Log.Error("tag_joins.json cannot be read; starting from an empty queue")
		return tags.Joins{}
	}
	return st
}

func (j *Joiner) save(st tags.Joins) {
	if err := tags.SaveJoins(j.d.cfg.Store.Root, st); err != nil {
		j.d.cfg.Log.Error("tag_joins.json cannot be written")
	}
}

// Reconcile makes the queue match the tags: it adds a queued entry for every
// (tag group, logged-in account carrying the tag) that has none, and removes
// the entries nobody wants any more (tag or group deleted, tag removed from the
// account, account removed). Joined and failed entries that are still wanted
// are kept. actor is the operator whose change caused it (audited when the
// join happens); 0 falls back to whoever last saved the tag.
func (j *Joiner) Reconcile(actor int64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.reconcileLocked(actor)
}

func (j *Joiner) reconcileLocked(actor int64) {
	root := j.d.cfg.Store.Root
	tf, err := tags.Load(root)
	if err != nil {
		return // unreadable tags: do not cancel anything on a guess
	}
	st := j.load()
	names, _ := j.d.cfg.Store.List()
	carry := map[string][]string{}
	for _, n := range names {
		h, err := j.d.cfg.Store.Home(n)
		if err != nil || !vault.Exists(h) {
			continue
		}
		cfg, err := accounts.LoadConfig(h)
		if err != nil {
			continue
		}
		for _, id := range cfg.Tags {
			carry[id] = append(carry[id], n)
		}
	}
	type key struct {
		tag  string
		chat int64
		acc  string
	}
	want := map[key]tags.Entry{}
	var order []key
	for _, t := range tf.Tags {
		for _, g := range t.Groups {
			for _, acc := range carry[t.ID] {
				if acc == g.Inviter {
					continue
				}
				k := key{t.ID, g.ChatID, acc}
				if _, dup := want[k]; dup {
					continue
				}
				a := actor
				if a == 0 {
					a = t.UpdatedBy
				}
				want[k] = tags.Entry{Tag: t.ID, Chat: g.ChatID, Account: acc, Status: tgagentv1.JoinStatusQueued, NextAt: j.now(), Updated: j.now(), Actor: a}
				order = append(order, k)
			}
		}
	}
	changed := false
	kept := make([]tags.Entry, 0, len(st.Entries))
	have := map[key]bool{}
	for _, e := range st.Entries {
		k := key{e.Tag, e.Chat, e.Account}
		if _, ok := want[k]; ok && !have[k] {
			kept = append(kept, e)
			have[k] = true
		} else {
			changed = true
		}
	}
	for _, k := range order {
		if !have[k] {
			kept = append(kept, want[k])
			changed = true
		}
	}
	if changed {
		st.Entries = kept
		j.save(st)
	}
}

// DropGroup forgets every join of one group of a tag (its inviter changed, so
// failed ones start over); a following Reconcile re-queues the wanted ones.
func (j *Joiner) DropGroup(tag string, chat int64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	st := j.load()
	var kept []tags.Entry
	for _, e := range st.Entries {
		if !(e.Tag == tag && e.Chat == chat && e.Status != tgagentv1.JoinStatusJoined) {
			kept = append(kept, e)
		}
	}
	if len(kept) != len(st.Entries) {
		st.Entries = kept
		j.save(st)
	}
}

// Retry puts failed joins of the tag back in the queue (chat 0 = all groups,
// account "" = all accounts) and returns how many.
func (j *Joiner) Retry(tag string, chat int64, account string, actor int64) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	st := j.load()
	n := 0
	for i := range st.Entries {
		e := &st.Entries[i]
		if e.Tag != tag || e.Status != tgagentv1.JoinStatusFailed || (chat != 0 && e.Chat != chat) || (account != "" && e.Account != account) {
			continue
		}
		e.Status, e.Reason, e.Attempts, e.Floods = tgagentv1.JoinStatusQueued, "", 0, 0
		e.NextAt, e.Updated, e.Actor = j.now(), j.now(), actor
		n++
	}
	if n > 0 {
		j.save(st)
	}
	return n
}

// nextDelay is how long until something can be attempted; ok is false when
// nothing is queued (the loop then sleeps until woken).
func (j *Joiner) nextDelay() (time.Duration, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	st := j.load()
	var first time.Time
	for _, e := range st.Entries {
		if e.Status == tgagentv1.JoinStatusQueued && (first.IsZero() || e.NextAt.Before(first)) {
			first = e.NextAt
		}
	}
	if first.IsZero() {
		return 0, false
	}
	at := first
	if p := st.LastJoinAt.Add(j.Pace); p.After(at) {
		at = p
	}
	if st.FloodUntil.After(at) {
		at = st.FloodUntil
	}
	d := at.Sub(j.now())
	if d < time.Second {
		d = time.Second
	}
	return d, true
}

// Run reconciles once (so a restart resumes the persisted queue) and then
// attempts joins as they come due, until ctx ends.
func (j *Joiner) Run(ctx context.Context) {
	j.Reconcile(0)
	for {
		j.Step(ctx)
		var tick <-chan time.Time
		stop := func() {}
		if d, ok := j.nextDelay(); ok {
			tick, stop = j.NewTimer(d)
		}
		select {
		case <-ctx.Done():
			stop()
			return
		case <-j.wake:
		case <-tick:
		}
		stop()
	}
}

type outcome struct {
	ok        bool
	cancelled bool
	reason    string
	perm      bool
	wait      time.Duration
	title     string
}

// Step runs at most one join attempt, if one is due and the pace allows. It
// reports whether an attempt was made. With nothing queued it touches nothing.
func (j *Joiner) Step(ctx context.Context) bool {
	j.mu.Lock()
	st := j.load()
	now := j.now()
	if now.Before(st.LastJoinAt.Add(j.Pace)) || now.Before(st.FloodUntil) {
		j.mu.Unlock()
		return false
	}
	pick := -1
	for i, e := range st.Entries {
		if e.Status == tgagentv1.JoinStatusQueued && !e.NextAt.After(now) && (pick < 0 || e.NextAt.Before(st.Entries[pick].NextAt)) {
			pick = i
		}
	}
	if pick < 0 {
		j.mu.Unlock()
		return false
	}
	e := st.Entries[pick]
	st.LastJoinAt = now // the pace counts from the start, so a crash cannot make it faster
	j.save(st)
	j.mu.Unlock()

	actx, cancel := context.WithTimeout(ctx, j.AttemptTime)
	out := j.attempt(actx, e)
	cancel()

	j.mu.Lock()
	defer j.mu.Unlock()
	st = j.load()
	i := st.Find(e.Tag, e.Chat, e.Account)
	if i < 0 || out.cancelled {
		if i >= 0 && out.cancelled {
			st.Entries = append(st.Entries[:i], st.Entries[i+1:]...)
			j.save(st)
		}
		return true
	}
	cur := &st.Entries[i]
	now = j.now()
	cur.Updated = now
	switch {
	case out.ok:
		cur.Status, cur.Reason, cur.NextAt = tgagentv1.JoinStatusJoined, "", time.Time{}
	case out.wait > 0:
		cur.Floods++
		cur.Reason = tgagentv1.JoinReasonFloodWait
		cur.NextAt = now.Add(out.wait + time.Second)
		if st.FloodUntil.Before(cur.NextAt) {
			st.FloodUntil = cur.NextAt
		}
		if cur.Floods > j.MaxFloods {
			cur.Status, cur.NextAt = tgagentv1.JoinStatusFailed, time.Time{}
		}
	default:
		cur.Attempts++
		cur.Reason = out.reason
		if out.perm || cur.Attempts >= j.MaxAttempts {
			cur.Status, cur.NextAt = tgagentv1.JoinStatusFailed, time.Time{}
		} else {
			bi := cur.Attempts - 1
			if bi >= len(j.Backoff) {
				bi = len(j.Backoff) - 1
			}
			cur.NextAt = now.Add(j.Backoff[bi])
		}
	}
	if out.title != "" {
		if st.Titles == nil {
			st.Titles = map[string]string{}
		}
		st.Titles[strconv.FormatInt(e.Chat, 10)] = out.title
	}
	j.save(st)
	j.d.cfg.Log.Info("tag join", "tag", e.Tag, "account", e.Account, "chat", e.Chat, "status", cur.Status, "reason", cur.Reason)
	return true
}

// wanted re-reads tags and configs: the tag, the group and the account's tag
// must all still exist, right now (T1: a removed tag cannot be used by a join
// already under way).
func (j *Joiner) wanted(e tags.Entry) (tags.Group, bool) {
	tf, err := tags.Load(j.d.cfg.Store.Root)
	if err != nil {
		return tags.Group{}, false
	}
	i := tf.Find(e.Tag)
	if i < 0 {
		return tags.Group{}, false
	}
	var g tags.Group
	found := false
	for _, x := range tf.Tags[i].Groups {
		if x.ChatID == e.Chat {
			g, found = x, true
		}
	}
	if !found {
		return tags.Group{}, false
	}
	h, err := j.d.cfg.Store.Home(e.Account)
	if err != nil || !j.d.cfg.Store.Exists(e.Account) {
		return tags.Group{}, false
	}
	cfg, err := accounts.LoadConfig(h)
	if err != nil {
		return tags.Group{}, false
	}
	for _, id := range cfg.Tags {
		if id == e.Tag {
			return g, true
		}
	}
	return tags.Group{}, false
}

func fromInvite(ie *agent.InviteError) outcome {
	return outcome{reason: ie.Reason, perm: ie.Permanent, wait: ie.Wait}
}

func (j *Joiner) auditJoin(account, tool string, chat int64, actor int64, o string) {
	h, err := j.d.cfg.Store.Home(account)
	if err != nil {
		return
	}
	_ = audit.New(h).Log(audit.Entry{Time: j.now().UTC(), Tool: tool, Peer: strconv.FormatInt(chat, 10), Actor: actor, Outcome: o})
}

func (j *Joiner) attempt(ctx context.Context, e tags.Entry) (out outcome) {
	g, ok := j.wanted(e)
	if !ok {
		return outcome{cancelled: true}
	}
	defer func() {
		o := "ok"
		switch {
		case out.cancelled:
			return
		case !out.ok && out.wait > 0:
			o = "error:" + tgagentv1.JoinReasonFloodWait
		case !out.ok:
			o = "error:" + out.reason
		}
		j.auditJoin(e.Account, "tag_join", e.Chat, e.Actor, o)
	}()

	store := j.d.cfg.Store
	if !store.Exists(g.Inviter) {
		return outcome{reason: tgagentv1.JoinReasonInviterMissing, perm: true}
	}
	if ih, _ := store.Home(g.Inviter); !vault.Exists(ih) {
		return outcome{reason: tgagentv1.JoinReasonInviterNotLoggedIn, perm: true}
	}
	if jh, _ := store.Home(e.Account); !vault.Exists(jh) {
		return outcome{reason: tgagentv1.JoinReasonNotLoggedIn, perm: true}
	}
	ia, err := j.d.acquire(ctx, g.Inviter)
	if err != nil {
		return outcome{reason: tgagentv1.JoinReasonInviterUnreachable}
	}
	defer j.d.release(ia)
	inv, ie := ia.conn.Agent.CreateTagInvite(ctx, e.Chat, j.LinkTTL)
	if ie != nil {
		j.auditJoin(g.Inviter, "tag_invite", e.Chat, e.Actor, "error:"+ie.Reason)
		return fromInvite(ie)
	}
	j.auditJoin(g.Inviter, "tag_invite", e.Chat, e.Actor, "ok")
	defer func() {
		// The link is revoked whatever happened, even if ctx is gone.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		res := "ok"
		if ia.conn.Agent.RevokeTagInvite(rctx, inv) != nil {
			res = "error:revoke_failed"
			j.d.cfg.Log.Warn("invite link could not be revoked; it is one-use and expires on its own", "chat", e.Chat)
		}
		j.auditJoin(g.Inviter, "tag_invite_revoke", e.Chat, e.Actor, res)
	}()
	title := inv.Title

	// The tag may have been changed while the link was being made.
	if _, ok := j.wanted(e); !ok {
		return outcome{cancelled: true}
	}
	ja, err := j.d.acquire(ctx, e.Account)
	if err != nil {
		return outcome{reason: tgagentv1.JoinReasonUnreachable}
	}
	defer j.d.release(ja)
	if ie := ja.conn.Agent.JoinViaTagInvite(ctx, inv); ie != nil {
		o := fromInvite(ie)
		o.title = title
		return o
	}
	return outcome{ok: true, title: title}
}
