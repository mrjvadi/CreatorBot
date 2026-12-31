package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"

	"github.com/mrjvadi/tgagent/internal/accounts"
	"github.com/mrjvadi/tgagent/internal/audit"
	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/policy"
	"github.com/mrjvadi/tgagent/internal/tags"
	"github.com/mrjvadi/tgagent/internal/vault"
)

// Tags (TAGS.md). Every subject here is admin-only: authAdmin runs first, so
// only the panel with an actor gets in, and every change is audited with that
// actor. MCP, the CLI and callers have no way to see or change a tag.

func tagsUnreadable() *errorsv1.Error {
	return fail(errorsv1.CodeFailedPrecondition, tgagentv1.ReasonTagsUnreadable, "tags.json cannot be read; fix it on the server")
}

func newTagID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "t_" + hex.EncodeToString(b)
}

// carriers maps tag id -> account names carrying it (sorted), reading each
// account's config. Unreadable configs carry nothing.
func (d *Daemon) carriers() (map[string][]string, []string) {
	names, _ := d.cfg.Store.List()
	out := map[string][]string{}
	for _, n := range names {
		h, err := d.cfg.Store.Home(n)
		if err != nil {
			continue
		}
		cfg, err := accounts.LoadConfig(h)
		if err != nil {
			continue
		}
		seen := map[string]bool{}
		for _, id := range cfg.Tags {
			if !seen[id] {
				seen[id] = true
				out[id] = append(out[id], n)
			}
		}
	}
	return out, names
}

func tagRefs(tf tags.File, ids []string) []tgagentv1.TagRef {
	var out []tgagentv1.TagRef
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if i := tf.Find(id); i >= 0 {
			out = append(out, tgagentv1.TagRef{ID: id, Name: tf.Tags[i].Name})
		}
	}
	return out
}

func tsString(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func (d *Daemon) tagInfo(t tags.Tag, carriers map[string][]string, joins tags.Joins) tgagentv1.TagInfo {
	allow := t.Policy.WriteAllow
	if allow == nil {
		allow = []string{}
	}
	callers := t.Policy.Callers
	if callers == nil {
		callers = []string{}
	}
	info := tgagentv1.TagInfo{ID: t.ID, Name: t.Name, Version: t.Version,
		Policy:    tgagentv1.Policy{WriteAllow: allow, Callers: callers, MaxNewRecipientsPerDay: t.Policy.MaxNewRecipientsPerDay, FloodWaitCapSeconds: t.Policy.FloodWaitCapSeconds},
		Groups:    []tgagentv1.TagGroupInfo{},
		Accounts:  append([]string{}, carriers[t.ID]...),
		CreatedAt: tsString(t.CreatedAt), UpdatedAt: tsString(t.UpdatedAt)}
	for _, g := range t.Groups {
		title := g.Title
		if title == "" {
			title = joins.Titles[itoa64(g.ChatID)]
		}
		gi := tgagentv1.TagGroupInfo{TagGroup: tgagentv1.TagGroup{ChatID: g.ChatID, Title: title, Inviter: g.Inviter}, Members: []tgagentv1.JoinState{}}
		for _, acc := range carriers[t.ID] {
			if acc == g.Inviter {
				gi.Members = append(gi.Members, tgagentv1.JoinState{Account: acc, Status: tgagentv1.JoinStatusInviter})
				continue
			}
			js := tgagentv1.JoinState{Account: acc, Status: tgagentv1.JoinStatusQueued}
			if i := joins.Find(t.ID, g.ChatID, acc); i >= 0 {
				e := joins.Entries[i]
				js.Status, js.Reason, js.Attempts = e.Status, e.Reason, e.Attempts
				if e.Status == tgagentv1.JoinStatusQueued && !e.NextAt.IsZero() {
					js.NextAttemptAt = rfc(e.NextAt)
				}
				js.UpdatedAt = rfc(e.Updated)
			} else if h, err := d.cfg.Store.Home(acc); err == nil && !vault.Exists(h) {
				js.Reason = tgagentv1.JoinReasonNotLoggedIn
			}
			gi.Members = append(gi.Members, js)
		}
		info.Groups = append(info.Groups, gi)
	}
	return info
}

func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

func (d *Daemon) tagReply(tf tags.File, id string) tgagentv1.TagReply {
	car, _ := d.carriers()
	joins, _ := tags.LoadJoins(d.cfg.Store.Root)
	return tgagentv1.TagReply{Tag: d.tagInfo(tf.Tags[tf.Find(id)], car, joins)}
}

func (d *Daemon) adminTags(ctx context.Context, r tgagentv1.TagsRequest) (tgagentv1.TagsReply, *errorsv1.Error) {
	if e := d.authAdmin(ctx, r.Admin); e != nil {
		return tgagentv1.TagsReply{}, e
	}
	if r.Validate() != nil {
		return tgagentv1.TagsReply{}, invalid(nil)
	}
	tf, err := tags.Load(d.cfg.Store.Root)
	if err != nil {
		return tgagentv1.TagsReply{}, tagsUnreadable()
	}
	car, _ := d.carriers()
	joins, _ := tags.LoadJoins(d.cfg.Store.Root)
	out := tgagentv1.TagsReply{Tags: []tgagentv1.TagInfo{}}
	for _, t := range tf.Tags {
		out.Tags = append(out.Tags, d.tagInfo(t, car, joins))
	}
	sort.SliceStable(out.Tags, func(i, j int) bool { return tags.NameKey(out.Tags[i].Name) < tags.NameKey(out.Tags[j].Name) })
	return out, nil
}

func (d *Daemon) tagAudit(tool string, id string, actor int64) {
	_ = audit.New(d.cfg.Store.Root).Log(audit.Entry{Time: d.cfg.Now().UTC(), Tool: tool, Peer: id, Actor: actor, Outcome: "ok"})
}

func (d *Daemon) accountAudit(h home.Home, tool, tagID string, actor int64) {
	_ = audit.New(h).Log(audit.Entry{Time: d.cfg.Now().UTC(), Tool: tool, Peer: tagID, Actor: actor, Outcome: "ok"})
}

func dedupe(in []string, fold bool) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, x := range in {
		x = strings.TrimSpace(x)
		k := x
		if fold {
			k = strings.ToLower(x)
		}
		if x == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, x)
	}
	return out
}

func (d *Daemon) adminTagSave(ctx context.Context, r tgagentv1.TagSaveRequest) (tgagentv1.TagReply, *errorsv1.Error) {
	if e := d.authAdmin(ctx, r.Admin); e != nil {
		return tgagentv1.TagReply{}, e
	}
	if r.Validate() != nil {
		return tgagentv1.TagReply{}, invalid(nil)
	}
	allow := dedupe(r.Policy.WriteAllow, true)
	callers := dedupe(r.Policy.Callers, false)
	np := policy.Policy{WriteAllow: &allow, Callers: callers, MaxNewRecipientsPerDay: r.Policy.MaxNewRecipientsPerDay, FloodWaitCapSeconds: r.Policy.FloodWaitCapSeconds}
	if err := np.Validate(); err != nil {
		return tgagentv1.TagReply{}, fail(errorsv1.CodeInvalidArgument, tgagentv1.ReasonInvalidInput, err.Error())
	}
	groups := make([]tags.Group, 0, len(r.Groups))
	for _, g := range r.Groups {
		if !d.cfg.Store.Exists(g.Inviter) {
			return tgagentv1.TagReply{}, fail(errorsv1.CodeInvalidArgument, tgagentv1.ReasonInviterNotFound, "the inviter account does not exist")
		}
		groups = append(groups, tags.Group{ChatID: g.ChatID, Title: strings.TrimSpace(g.Title), Inviter: g.Inviter})
	}
	name := strings.TrimSpace(r.Name)

	d.tagMu.Lock()
	defer d.tagMu.Unlock()
	tf, err := tags.Load(d.cfg.Store.Root)
	if err != nil {
		return tgagentv1.TagReply{}, tagsUnreadable()
	}
	now := d.cfg.Now().UTC()
	id := r.ID
	tool := "admin:tag_update"
	var changedGroups []int64 // chats whose inviter changed: failed joins start over
	if id == "" {
		tool = "admin:tag_create"
		if tf.NameTaken(name, "") {
			return tgagentv1.TagReply{}, fail(errorsv1.CodeConflict, tgagentv1.ReasonTagNameTaken, "a tag with this name exists")
		}
		id = newTagID()
		for tf.Find(id) >= 0 {
			id = newTagID()
		}
		tf.Tags = append(tf.Tags, tags.Tag{ID: id, Name: name, Version: 1, Policy: tags.Policy{WriteAllow: allow, Callers: callers,
			MaxNewRecipientsPerDay: np.MaxNewRecipientsPerDay, FloodWaitCapSeconds: np.FloodWaitCapSeconds},
			Groups: groups, CreatedAt: now, UpdatedAt: now, UpdatedBy: r.Actor})
	} else {
		i := tf.Find(id)
		if i < 0 {
			return tgagentv1.TagReply{}, fail(errorsv1.CodeNotFound, tgagentv1.ReasonTagNotFound, "tag not found")
		}
		if tf.Tags[i].Version != r.Version {
			return tgagentv1.TagReply{}, fail(errorsv1.CodeConflict, tgagentv1.ReasonVersionConflict, "the tag changed since you read it; reload").
				WithDetail(tgagentv1.DetailVersion, itoa(tf.Tags[i].Version))
		}
		if tf.NameTaken(name, id) {
			return tgagentv1.TagReply{}, fail(errorsv1.CodeConflict, tgagentv1.ReasonTagNameTaken, "a tag with this name exists")
		}
		old := tf.Tags[i]
		for _, g := range groups {
			for _, og := range old.Groups {
				if og.ChatID == g.ChatID && og.Inviter != g.Inviter {
					changedGroups = append(changedGroups, g.ChatID)
				}
			}
		}
		t := &tf.Tags[i]
		t.Name, t.Version, t.UpdatedAt, t.UpdatedBy = name, old.Version+1, now, r.Actor
		t.Policy = tags.Policy{WriteAllow: allow, Callers: callers, MaxNewRecipientsPerDay: np.MaxNewRecipientsPerDay, FloodWaitCapSeconds: np.FloodWaitCapSeconds}
		t.Groups = groups
	}
	if err := tags.Save(d.cfg.Store.Root, tf); err != nil {
		return tgagentv1.TagReply{}, fail(errorsv1.CodeInternal, "internal", "could not save the tag")
	}
	d.tagAudit(tool, id, r.Actor)
	d.cfg.Log.Info("tag saved", "tag", id, "actor", r.Actor, "version", tf.Tags[tf.Find(id)].Version)
	for _, c := range changedGroups {
		d.joiner.DropGroup(id, c)
	}
	d.joiner.Reconcile(r.Actor)
	d.joiner.Wake()
	return d.tagReply(tf, id), nil
}

func (d *Daemon) adminTagDelete(ctx context.Context, r tgagentv1.TagDeleteRequest) (tgagentv1.TagDeleteReply, *errorsv1.Error) {
	if e := d.authAdmin(ctx, r.Admin); e != nil {
		return tgagentv1.TagDeleteReply{}, e
	}
	if r.Validate() != nil {
		return tgagentv1.TagDeleteReply{}, invalid(nil)
	}
	d.tagMu.Lock()
	defer d.tagMu.Unlock()
	tf, err := tags.Load(d.cfg.Store.Root)
	if err != nil {
		return tgagentv1.TagDeleteReply{}, tagsUnreadable()
	}
	i := tf.Find(r.ID)
	if i < 0 {
		return tgagentv1.TagDeleteReply{}, fail(errorsv1.CodeNotFound, tgagentv1.ReasonTagNotFound, "tag not found")
	}
	if tf.Tags[i].Version != r.Version {
		return tgagentv1.TagDeleteReply{}, fail(errorsv1.CodeConflict, tgagentv1.ReasonVersionConflict, "the tag changed since you read it; reload").
			WithDetail(tgagentv1.DetailVersion, itoa(tf.Tags[i].Version))
	}
	car, _ := d.carriers()
	// First the definition: from here on no decision sees the tag (T1, T7).
	tf.Tags = append(tf.Tags[:i], tf.Tags[i+1:]...)
	if err := tags.Save(d.cfg.Store.Root, tf); err != nil {
		return tgagentv1.TagDeleteReply{}, fail(errorsv1.CodeInternal, "internal", "could not save")
	}
	d.tagAudit("admin:tag_delete", r.ID, r.Actor)
	n := 0
	for _, acc := range car[r.ID] {
		h, err := d.cfg.Store.Home(acc)
		if err != nil {
			continue
		}
		cfg, err := accounts.LoadConfig(h)
		if err != nil {
			continue
		}
		cfg.Tags = without(cfg.Tags, r.ID)
		if accounts.SaveConfig(h, cfg) == nil {
			n++
			d.accountAudit(h, "admin:tag_unassign", r.ID, r.Actor)
		}
	}
	d.cfg.Log.Info("tag deleted", "tag", r.ID, "actor", r.Actor, "accounts", n)
	d.joiner.Reconcile(r.Actor)
	return tgagentv1.TagDeleteReply{Deleted: true, Accounts: n}, nil
}

func without(ids []string, drop string) []string {
	var out []string
	for _, x := range ids {
		if x != drop {
			out = append(out, x)
		}
	}
	return out
}

func (d *Daemon) adminAccountTags(ctx context.Context, r tgagentv1.AccountTagsRequest) (tgagentv1.AccountTagsReply, *errorsv1.Error) {
	if e := d.authAdmin(ctx, r.Admin); e != nil {
		return tgagentv1.AccountTagsReply{}, e
	}
	if r.Validate() != nil {
		return tgagentv1.AccountTagsReply{}, invalid(nil)
	}
	d.tagMu.Lock()
	defer d.tagMu.Unlock()
	tf, err := tags.Load(d.cfg.Store.Root)
	if err != nil {
		return tgagentv1.AccountTagsReply{}, tagsUnreadable()
	}
	for _, id := range r.Add {
		if tf.Find(id) < 0 {
			return tgagentv1.AccountTagsReply{}, fail(errorsv1.CodeInvalidArgument, tgagentv1.ReasonTagNotFound, "a tag to add does not exist")
		}
	}
	type change struct {
		h        home.Home
		cfg      accounts.Config
		added    []string
		removed  []string
		newCount int
	}
	var changes []change
	for _, n := range r.Accounts {
		h, e := d.existing(n)
		if e != nil {
			return tgagentv1.AccountTagsReply{}, e
		}
		cfg, err := accounts.LoadConfig(h)
		if err != nil {
			return tgagentv1.AccountTagsReply{}, fail(errorsv1.CodeInternal, "internal", "an account config cannot be read")
		}
		have := map[string]bool{}
		var next []string
		for _, id := range cfg.Tags {
			if tf.Find(id) < 0 || have[id] { // stale ids are dropped on the way
				continue
			}
			have[id] = true
			next = append(next, id)
		}
		c := change{h: h, cfg: cfg}
		for _, id := range r.Remove {
			if have[id] {
				have[id] = false
				c.removed = append(c.removed, id)
			}
		}
		var kept []string
		for _, id := range next {
			if have[id] {
				kept = append(kept, id)
			}
		}
		for _, id := range r.Add {
			if !have[id] {
				have[id] = true
				kept = append(kept, id)
				c.added = append(c.added, id)
			}
		}
		if len(kept) > tgagentv1.MaxTagsPerAccount {
			return tgagentv1.AccountTagsReply{}, fail(errorsv1.CodeFailedPrecondition, tgagentv1.ReasonTooManyTags, "an account can have at most 16 tags")
		}
		c.cfg.Tags = kept
		changes = append(changes, c)
	}
	// Validation done: apply. A write failure stops here and says so; the ones
	// already written are valid on their own (each account is independent).
	for _, c := range changes {
		if err := accounts.SaveConfig(c.h, c.cfg); err != nil {
			return tgagentv1.AccountTagsReply{}, fail(errorsv1.CodeInternal, "internal", "could not save an account config")
		}
		for _, id := range c.added {
			d.accountAudit(c.h, "admin:tag_assign", id, r.Actor)
		}
		for _, id := range c.removed {
			d.accountAudit(c.h, "admin:tag_unassign", id, r.Actor)
		}
	}
	d.joiner.Reconcile(r.Actor)
	d.joiner.Wake()
	out := tgagentv1.AccountTagsReply{Accounts: []tgagentv1.AccountSummary{}}
	for _, n := range r.Accounts {
		out.Accounts = append(out.Accounts, d.summary(n))
	}
	return out, nil
}

func (d *Daemon) adminJoinRetry(ctx context.Context, r tgagentv1.JoinRetryRequest) (tgagentv1.JoinRetryReply, *errorsv1.Error) {
	if e := d.authAdmin(ctx, r.Admin); e != nil {
		return tgagentv1.JoinRetryReply{}, e
	}
	if r.Validate() != nil {
		return tgagentv1.JoinRetryReply{}, invalid(nil)
	}
	tf, err := tags.Load(d.cfg.Store.Root)
	if err != nil {
		return tgagentv1.JoinRetryReply{}, tagsUnreadable()
	}
	if tf.Find(r.TagID) < 0 {
		return tgagentv1.JoinRetryReply{}, fail(errorsv1.CodeNotFound, tgagentv1.ReasonTagNotFound, "tag not found")
	}
	n := d.joiner.Retry(r.TagID, r.ChatID, r.Account, r.Actor)
	d.tagAudit("admin:tag_join_retry", r.TagID, r.Actor)
	d.joiner.Wake()
	return tgagentv1.JoinRetryReply{Requeued: n}, nil
}
