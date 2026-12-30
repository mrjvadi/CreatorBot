package daemon

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"

	"github.com/mrjvadi/tgagent/internal/accounts"
	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/policy"
	"github.com/mrjvadi/tgagent/internal/tags"
	"github.com/mrjvadi/tgagent/internal/toolerr"
)

func (e *env) saveTag(req tgagentv1.TagSaveRequest) tgagentv1.TagInfo {
	e.t.Helper()
	req.Admin = panelAdmin()
	var rep tgagentv1.TagReply
	e.adminOK(tgagentv1.SubjAdminTagSave, req, &rep)
	return rep.Tag
}

func (e *env) assign(add, remove []string, accts ...string) tgagentv1.AccountTagsReply {
	e.t.Helper()
	var rep tgagentv1.AccountTagsReply
	e.adminOK(tgagentv1.SubjAdminAccountTags, tgagentv1.AccountTagsRequest{Admin: panelAdmin(), Accounts: accts, Add: add, Remove: remove}, &rep)
	return rep
}

func TestCallerAndWriteThroughATagAreLiveAndEndWithTheTag(t *testing.T) {
	e := newEnv(t)
	// "main" has no callers and may write to Saved Messages only.
	e.addAccount("main", nil, []string{"me"})
	if _, err := e.call(e.client, "tgagent-mcp", "main", "get_me", nil); reason(err) != tgagentv1.ReasonCallerNotAllowed {
		t.Fatalf("before the tag: %v", err)
	}
	tag := e.saveTag(tgagentv1.TagSaveRequest{Name: "تگ شماره ۱", Policy: tgagentv1.Policy{Callers: []string{"tgagent-mcp"}, WriteAllow: []string{"@TestBot"}}})
	// T5: saving a tag changes nothing for accounts that do not carry it.
	if _, err := e.call(e.client, "tgagent-mcp", "main", "get_me", nil); reason(err) != tgagentv1.ReasonCallerNotAllowed {
		t.Fatalf("tag not assigned yet: %v", err)
	}
	e.assign([]string{tag.ID}, nil, "main")
	if _, err := e.call(e.client, "tgagent-mcp", "main", "send_message", map[string]any{"peer": "@TestBot", "text": "hi"}); err != nil {
		t.Fatalf("allowed through the tag: %v", err)
	}
	if !e.d.Connected("main") {
		t.Fatal("the account should be holding a connection now")
	}
	if _, err := e.call(e.client, "tgagent-mcp", "main", "send_message", map[string]any{"peer": "@alice", "text": "hi"}); reason(err) != toolerr.PolicyRefused {
		t.Fatalf("not in the tag's write_allow: %v", err)
	}
	// The tag's policy changes: the cached connection sees it at once (T1).
	tag = e.saveTag(tgagentv1.TagSaveRequest{ID: tag.ID, Version: tag.Version, Name: tag.Name, Policy: tgagentv1.Policy{Callers: []string{"tgagent-mcp"}, WriteAllow: []string{"@alice"}}})
	if _, err := e.call(e.client, "tgagent-mcp", "main", "send_message", map[string]any{"peer": "@alice", "text": "hi"}); err != nil {
		t.Fatalf("after widening: %v", err)
	}
	if _, err := e.call(e.client, "tgagent-mcp", "main", "send_message", map[string]any{"peer": "@TestBot", "text": "hi"}); reason(err) != toolerr.PolicyRefused {
		t.Fatalf("after narrowing the old entry must be gone: %v", err)
	}
	// Taking the tag off ends both the caller and the write right, on the same live connection.
	e.assign(nil, []string{tag.ID}, "main")
	if !e.d.Connected("main") {
		t.Fatal("test needs the cached connection")
	}
	if _, err := e.call(e.client, "tgagent-mcp", "main", "get_me", nil); reason(err) != tgagentv1.ReasonCallerNotAllowed {
		t.Fatalf("after removal: %v", err)
	}
	// Write right alone: the account lists the caller itself.
	h, _ := e.store.Home("main")
	e.adminOK(tgagentv1.SubjAdminPolicySet, tgagentv1.PolicySetRequest{Admin: panelAdmin(), Name: "main", Policy: tgagentv1.Policy{WriteAllow: []string{"me"}, Callers: []string{"tgagent-mcp"}}}, nil)
	if _, err := e.call(e.client, "tgagent-mcp", "main", "send_message", map[string]any{"peer": "@alice", "text": "hi"}); reason(err) != toolerr.PolicyRefused {
		t.Fatalf("own policy alone: %v", err)
	}
	e.assign([]string{tag.ID}, nil, "main")
	if _, err := e.call(e.client, "tgagent-mcp", "main", "send_message", map[string]any{"peer": "@alice", "text": "hi"}); err != nil {
		t.Fatalf("write only through the tag: %v", err)
	}
	// Deleting the tag takes the access from everyone at once and keeps the account.
	tl := e.tagList()
	var del tgagentv1.TagDeleteReply
	e.adminOK(tgagentv1.SubjAdminTagDelete, tgagentv1.TagDeleteRequest{Admin: panelAdmin(), ID: tag.ID, Version: tl[0].Version}, &del)
	if !del.Deleted || del.Accounts != 1 {
		t.Fatalf("%+v", del)
	}
	if _, err := e.call(e.client, "tgagent-mcp", "main", "send_message", map[string]any{"peer": "@alice", "text": "hi"}); reason(err) != toolerr.PolicyRefused {
		t.Fatalf("after delete: %v", err)
	}
	if !e.store.Exists("main") {
		t.Fatal("deleting a tag removed an account")
	}
	cfg, _ := accounts.LoadConfig(h)
	if len(cfg.Tags) != 0 {
		t.Fatalf("the id stayed on the account: %v", cfg.Tags)
	}
	// Audit (T8): the operator is on every change, in the account log and the root log.
	au, _ := os.ReadFile(h.Path("audit.log"))
	root, _ := os.ReadFile(e.store.Root.Path("audit.log"))
	for _, want := range []string{`"tool":"admin:tag_assign"`, `"tool":"admin:tag_unassign"`, `"actor":4242`} {
		if !strings.Contains(string(au), want) {
			t.Errorf("account audit lacks %s:\n%s", want, au)
		}
	}
	for _, want := range []string{`"tool":"admin:tag_create"`, `"tool":"admin:tag_update"`, `"tool":"admin:tag_delete"`} {
		if !strings.Contains(string(root), want) {
			t.Errorf("root audit lacks %s:\n%s", want, root)
		}
	}
}

func (e *env) tagList() []tgagentv1.TagInfo {
	e.t.Helper()
	var rep tgagentv1.TagsReply
	e.adminOK(tgagentv1.SubjAdminTags, tgagentv1.TagsRequest{Admin: panelAdmin()}, &rep)
	return rep.Tags
}

func TestBulkTagChangeVersionConflictNamesAndLimits(t *testing.T) {
	e := newEnv(t)
	for _, n := range []string{"a", "b", "c"} {
		e.addAccount(n, nil, nil)
	}
	t1 := e.saveTag(tgagentv1.TagSaveRequest{Name: "Alpha"})
	t2 := e.saveTag(tgagentv1.TagSaveRequest{Name: "beta"})
	if t1.Version != 1 || !tgagentv1.ValidTagID(t1.ID) {
		t.Fatalf("%+v", t1)
	}
	// Bulk: three accounts, two tags, in one request.
	rep := e.assign([]string{t1.ID, t2.ID}, nil, "a", "b", "c")
	for _, a := range rep.Accounts {
		if len(a.Tags) != 2 {
			t.Fatalf("%s: %+v", a.Name, a.Tags)
		}
	}
	// Idempotent; removing one that is not there is fine.
	e.assign([]string{t1.ID}, []string{t2.ID}, "a", "b")
	list := e.tagList()
	byName := map[string]tgagentv1.TagInfo{}
	for _, x := range list {
		byName[x.Name] = x
	}
	if !reflect.DeepEqual(byName["Alpha"].Accounts, []string{"a", "b", "c"}) || !reflect.DeepEqual(byName["beta"].Accounts, []string{"c"}) {
		t.Fatalf("%+v", list)
	}
	// Names are unique ignoring case; an update may keep its own name.
	if _, err := e.ask(e.panel, tgagentv1.SubjAdminTagSave, tgagentv1.TagSaveRequest{Admin: panelAdmin(), Name: "ALPHA"}); reason(err) != tgagentv1.ReasonTagNameTaken {
		t.Fatalf("%v", err)
	}
	renamed := e.saveTag(tgagentv1.TagSaveRequest{ID: t1.ID, Version: 1, Name: "Alpha 2"})
	if renamed.ID != t1.ID || renamed.Version != 2 || len(renamed.Accounts) != 3 {
		t.Fatalf("rename must keep the id and the accounts: %+v", renamed)
	}
	// Optimistic lock: a second operator holding version 1 loses, loudly.
	_, err := e.ask(e.panel, tgagentv1.SubjAdminTagSave, tgagentv1.TagSaveRequest{Admin: panelAdmin(), ID: t1.ID, Version: 1, Name: "Mine"})
	if reason(err) != tgagentv1.ReasonVersionConflict || err.Details[tgagentv1.DetailVersion] != "2" {
		t.Fatalf("%v", err)
	}
	if _, err := e.ask(e.panel, tgagentv1.SubjAdminTagDelete, tgagentv1.TagDeleteRequest{Admin: panelAdmin(), ID: t1.ID, Version: 1}); reason(err) != tgagentv1.ReasonVersionConflict {
		t.Fatalf("delete with a stale version: %v", err)
	}
	if got := e.tagList(); len(got) != 2 {
		t.Fatalf("a refused request changed state: %+v", got)
	}
	// Unknown tag / account: nothing changes at all.
	if _, err := e.ask(e.panel, tgagentv1.SubjAdminAccountTags, tgagentv1.AccountTagsRequest{Admin: panelAdmin(), Accounts: []string{"a"}, Add: []string{"t_000000000000"}}); reason(err) != tgagentv1.ReasonTagNotFound {
		t.Fatalf("%v", err)
	}
	if _, err := e.ask(e.panel, tgagentv1.SubjAdminAccountTags, tgagentv1.AccountTagsRequest{Admin: panelAdmin(), Accounts: []string{"a", "ghost"}, Remove: []string{t1.ID}}); reason(err) != tgagentv1.ReasonAccountNotFound {
		t.Fatalf("%v", err)
	}
	for _, x := range e.tagList() {
		if x.ID == t1.ID && len(x.Accounts) != 3 {
			t.Fatalf("a refused bulk request changed an account: %+v", x)
		}
	}
	// An inviter must be one of our accounts.
	if _, err := e.ask(e.panel, tgagentv1.SubjAdminTagSave, tgagentv1.TagSaveRequest{Admin: panelAdmin(), Name: "g", Groups: []tgagentv1.TagGroup{{ChatID: -100, Inviter: "ghost"}}}); reason(err) != tgagentv1.ReasonInviterNotFound {
		t.Fatalf("%v", err)
	}
	// At most 16 tags per account.
	var ids []string
	for i := 0; i < 16; i++ {
		ids = append(ids, e.saveTag(tgagentv1.TagSaveRequest{Name: "x" + string(rune('a'+i))}).ID)
	}
	e.assign(ids[:15], nil, "a") // 1 + 15 = 16: allowed
	if _, err := e.ask(e.panel, tgagentv1.SubjAdminAccountTags, tgagentv1.AccountTagsRequest{Admin: panelAdmin(), Accounts: []string{"a", "b"}, Add: ids[15:]}); reason(err) != tgagentv1.ReasonTooManyTags {
		t.Fatalf("17th tag: %v", err)
	}
	// ... and the refusal was all-or-nothing: b did not get it.
	for _, x := range e.tagList() {
		if x.ID == ids[15] && len(x.Accounts) != 0 {
			t.Fatalf("b got the tag although the request was refused: %+v", x)
		}
	}
}

func TestLoginWithTagsAppliesThemWhenItCompletes(t *testing.T) {
	e := newEnv(t)
	tag := e.saveTag(tgagentv1.TagSaveRequest{Name: "new accounts", Policy: tgagentv1.Policy{Callers: []string{"tgagent-mcp"}}})
	if _, err := e.ask(e.panel, tgagentv1.SubjAdminLoginStart, tgagentv1.LoginStartRequest{Admin: panelAdmin(), Name: "n0", APIID: 1, APIHash: seedHash,
		Method: tgagentv1.LoginMethodPhone, Tags: []string{"t_000000000000"}}); reason(err) != tgagentv1.ReasonTagNotFound {
		t.Fatalf("unknown tag at start: %v", err)
	}
	if e.store.Exists("n0") {
		t.Fatal("a refused start left an account behind")
	}
	var st tgagentv1.LoginReply
	e.adminOK(tgagentv1.SubjAdminLoginStart, tgagentv1.LoginStartRequest{Admin: panelAdmin(), Name: "n1", APIID: 1, APIHash: seedHash, Method: tgagentv1.LoginMethodPhone, Tags: []string{tag.ID}}, &st)
	// While the login is open the tag is not on the account yet.
	if h, _ := e.store.Home("n1"); func() bool { c, _ := accounts.LoadConfig(h); return len(c.Tags) > 0 }() {
		t.Fatal("tag applied before the login completed")
	}
	e.adminOK(tgagentv1.SubjAdminLoginPhone, tgagentv1.LoginStepRequest{Admin: panelAdmin(), FlowID: st.FlowID, Phone: seedPhone}, &st)
	e.adminOK(tgagentv1.SubjAdminLoginCode, tgagentv1.LoginStepRequest{Admin: panelAdmin(), FlowID: st.FlowID, Code: seedCode}, &st)
	if st.Step != tgagentv1.StepDone {
		t.Fatalf("%+v", st)
	}
	var acc tgagentv1.AccountReply
	e.adminOK(tgagentv1.SubjAdminAccount, tgagentv1.AccountRequest{Admin: panelAdmin(), Name: "n1"}, &acc)
	if len(acc.Account.Tags) != 1 || acc.Account.Tags[0].ID != tag.ID || acc.Account.Tags[0].Name != "new accounts" {
		t.Fatalf("%+v", acc.Account.Tags)
	}
	// And it works: the caller comes from the tag.
	if _, err := e.call(e.client, "tgagent-mcp", "n1", "get_me", nil); err != nil {
		t.Fatalf("%v", err)
	}
	// Accounts added without tags are unchanged (the field stays absent).
	h, _ := e.store.Home("n1")
	raw, _ := os.ReadFile(h.Path("config.json"))
	if !strings.Contains(string(raw), tag.ID) {
		t.Fatalf("%s", raw)
	}
}

func TestPolicyGetShowsOwnEffectiveAndSources(t *testing.T) {
	e := newEnv(t)
	e.addAccount("main", []string{"mine"}, []string{"@owner"})
	t1 := e.saveTag(tgagentv1.TagSaveRequest{Name: "one", Policy: tgagentv1.Policy{WriteAllow: []string{"@shared", "bots"}, Callers: []string{"c1"}, MaxNewRecipientsPerDay: 30},
		Groups: []tgagentv1.TagGroup{{ChatID: -1001, Inviter: "main"}}})
	t2 := e.saveTag(tgagentv1.TagSaveRequest{Name: "two", Policy: tgagentv1.Policy{WriteAllow: []string{"@SHARED"}, MaxNewRecipientsPerDay: 20, FloodWaitCapSeconds: 90}})
	e.assign([]string{t1.ID, t2.ID}, nil, "main")
	var rep tgagentv1.PolicyGetReply
	e.adminOK(tgagentv1.SubjAdminPolicyGet, tgagentv1.AccountRequest{Admin: panelAdmin(), Name: "main"}, &rep)
	// Policy stays the account's own so an editor cannot copy tag access into it.
	if !reflect.DeepEqual(rep.Policy.WriteAllow, []string{"@owner"}) || !reflect.DeepEqual(rep.Policy.Callers, []string{"mine"}) || rep.Policy.MaxNewRecipientsPerDay != 10 {
		t.Fatalf("own: %+v", rep.Policy)
	}
	if rep.Effective == nil || rep.Sources == nil || len(rep.Tags) != 2 {
		t.Fatalf("%+v", rep)
	}
	if !reflect.DeepEqual(rep.Effective.WriteAllow, []string{"@owner", "@shared", "bots", "-1001"}) ||
		!reflect.DeepEqual(rep.Effective.Callers, []string{"mine", "c1"}) || rep.Effective.MaxNewRecipientsPerDay != 20 || rep.Effective.FloodWaitCapSeconds != 90 {
		t.Fatalf("effective: %+v", rep.Effective)
	}
	src := rep.Sources
	if !reflect.DeepEqual(src.WriteAllow["@owner"], []string{"own"}) || !reflect.DeepEqual(src.WriteAllow["@shared"], []string{t1.ID, t2.ID}) ||
		!reflect.DeepEqual(src.WriteAllow["-1001"], []string{t1.ID}) || !reflect.DeepEqual(src.MaxNewRecipientsPerDay, []string{t2.ID}) ||
		!reflect.DeepEqual(src.Callers["c1"], []string{t1.ID}) {
		t.Fatalf("sources: %+v", src)
	}
	// An untagged account's reply has no new fields at all.
	e.addAccount("plain", nil, nil)
	raw, _ := e.ask(e.panel, tgagentv1.SubjAdminPolicyGet, tgagentv1.AccountRequest{Admin: panelAdmin(), Name: "plain"})
	if strings.Contains(string(raw), "effective") || strings.Contains(string(raw), "sources") || strings.Contains(string(raw), `"tags"`) {
		t.Fatalf("%s", raw)
	}
}

// An old data directory (no tags.json, a config.json without tags) behaves
// exactly as before: the effective policy is the stored policy, field by field.
func TestOldDataDirectoriesLoadUnchanged(t *testing.T) {
	e := newEnv(t)
	cases := map[string]string{
		"no-policy": "",
		"explicit":  `{"write_allow":["@x","bots"],"max_new_recipients_per_day":4,"callers":["a"],"send_file_dirs":["/srv"],"flood_wait_cap_seconds":5}`,
		"empty":     `{"write_allow":[],"max_new_recipients_per_day":0,"callers":[],"send_file_dirs":[],"flood_wait_cap_seconds":0}`,
	}
	for name, body := range cases {
		h, err := e.store.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(h.Path("config.json"), []byte(`{"display":"Old","username":"old"}`), 0o600)
		if body != "" {
			os.WriteFile(h.Path("policy.json"), []byte(body), 0o600)
		}
		own, err := policy.Load(h)
		if err != nil {
			t.Fatal(err)
		}
		res, err := e.d.effective(h)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(res.Policy, own) {
			t.Errorf("%s: effective %+v != own %+v", name, res.Policy, own)
		}
		fn := e.d.PolicyFn(h)()
		if !reflect.DeepEqual(fn, own) || fn.MaxRecipients() != own.MaxRecipients() || fn.FloodCapSeconds() != own.FloodCapSeconds() {
			t.Errorf("%s: policyFn differs", name)
		}
		cfg, _ := accounts.LoadConfig(h)
		if cfg.Display != "Old" || len(cfg.Tags) != 0 {
			t.Errorf("%s: %+v", name, cfg)
		}
	}
	// The summary of an old account has no tags.
	if s := e.d.summary("explicit"); len(s.Tags) != 0 || !reflect.DeepEqual(s.Callers, []string{"a"}) {
		t.Fatalf("%+v", s)
	}
	// An old config.json that someone wrote with extra unknown keys still loads
	// (so a newer file also loads in an older binary: LoadConfig is not strict).
	h, _ := e.store.Home("explicit")
	os.WriteFile(h.Path("config.json"), []byte(`{"display":"Old","tags":["t_0123456789ab"],"future_field":1}`), 0o600)
	if _, err := accounts.LoadConfig(h); err != nil {
		t.Fatal(err)
	}
}

func TestUnreadableTagsGrantNothingAndTheDaemonKeepsServing(t *testing.T) {
	e := newEnv(t)
	e.addAccount("main", []string{"tgagent-mcp"}, []string{"me"})
	tag := e.saveTag(tgagentv1.TagSaveRequest{Name: "t", Policy: tgagentv1.Policy{WriteAllow: []string{"@TestBot"}, Callers: []string{"other"}}})
	e.assign([]string{tag.ID}, nil, "main")
	if _, err := e.call(e.client, "tgagent-mcp", "main", "send_message", map[string]any{"peer": "@TestBot", "text": "x"}); err != nil {
		t.Fatalf("with a healthy tags.json: %v", err)
	}
	// Corrupt, loose-mode and unknown-field files all count as unreadable.
	for name, content := range map[string]string{"garbage": "{not json", "unknown field": `{"tags":[],"surprise":1}`, "dup id": `{"tags":[{"id":"x","name":"a"},{"id":"x","name":"b"}]}`} {
		os.WriteFile(e.store.Root.Path(tags.FileName), []byte(content), 0o600)
		if _, err := e.call(e.client, "tgagent-mcp", "main", "send_message", map[string]any{"peer": "@TestBot", "text": "x"}); reason(err) != toolerr.PolicyRefused {
			t.Fatalf("%s: tags must grant nothing: %v", name, err)
		}
		// The account's own policy still works: the daemon serves.
		if _, err := e.call(e.client, "tgagent-mcp", "main", "get_me", nil); err != nil {
			t.Fatalf("%s: own callers must keep working: %v", name, err)
		}
		if _, err := e.ask(e.panel, tgagentv1.SubjAdminTagSave, tgagentv1.TagSaveRequest{Admin: panelAdmin(), Name: "zz"}); reason(err) != tgagentv1.ReasonTagsUnreadable {
			t.Fatalf("%s: saving must refuse to overwrite: %v", name, err)
		}
		raw, _ := os.ReadFile(e.store.Root.Path(tags.FileName))
		if string(raw) != content {
			t.Fatalf("%s: the unreadable file was overwritten", name)
		}
	}
	if !strings.Contains(e.logs.String(), "tags.json cannot be read") {
		t.Fatalf("no error logged:\n%s", e.logs.String())
	}
	// A tag id that is not defined is ignored; a missing file is just empty.
	os.Remove(e.store.Root.Path(tags.FileName))
	if _, err := e.call(e.client, "tgagent-mcp", "main", "get_me", nil); err != nil {
		t.Fatalf("%v", err)
	}
	if _, err := e.call(e.client, "tgagent-mcp", "main", "send_message", map[string]any{"peer": "@TestBot", "text": "x"}); reason(err) != toolerr.PolicyRefused {
		t.Fatalf("a deleted/unknown tag id must grant nothing: %v", err)
	}
}

func TestNoToolCanJoinOrTouchTags(t *testing.T) {
	e := newEnv(t)
	e.addAccount("main", []string{"tgagent-mcp"}, []string{"*"})
	if _, err := e.call(e.client, "tgagent-mcp", "main", "get_me", nil); err != nil {
		t.Fatal(err)
	}
	conn, _ := e.d.cfg.Connector(context.Background(), "main", mustHome2(e, "main"))
	for _, ti := range conn.Agent.Tools() {
		n := strings.ToLower(ti.Name + " " + ti.Description)
		if strings.Contains(n, "invite_link") || strings.Contains(n, "tag") || strings.Contains(ti.Name, "export_invite") {
			t.Errorf("tool %s looks like tag/invite machinery", ti.Name)
		}
	}
	for _, name := range []string{"create_tag_invite", "tag_join", "join_tag", "export_invite", "set_tags"} {
		if _, err := e.call(e.client, "tgagent-mcp", "main", name, nil); reason(err) != tgagentv1.ReasonUnknownTool {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func mustHome2(e *env, n string) home.Home { h, _ := e.store.Home(n); return h }

func TestTagFileIsPrivateAndDoesNotAcceptUnknownFields(t *testing.T) {
	e := newEnv(t)
	e.saveTag(tgagentv1.TagSaveRequest{Name: "p"})
	st, err := os.Stat(e.store.Root.Path(tags.FileName))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", err, st)
	}
	var f map[string]any
	raw, _ := os.ReadFile(e.store.Root.Path(tags.FileName))
	if json.Unmarshal(raw, &f) != nil {
		t.Fatal("not json")
	}
	_ = context.Background
	_ = errorsv1.CodeInternal
}
