package policy

import (
	"os"
	"strings"
	"testing"

	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/toolerr"
)

func load(t *testing.T, content string) Policy {
	h := home.Home{Dir: t.TempDir()}
	if content != "" {
		if err := os.WriteFile(h.Path(FileName), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p, err := Load(h)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

var (
	bot    = Target{Kind: KindBot, ID: 100, Username: "SomeBot"}
	person = Target{Kind: KindUser, ID: 200, Username: "alice"}
	saved  = Target{Kind: KindSaved, ID: 1}
	chanl  = Target{Kind: KindChannel, ID: -1001234, Username: "news"}
	inv    = Target{Kind: KindInvite, Invite: "AbCd"}
)

func TestDefaultSavedOnly(t *testing.T) {
	p := load(t, "")
	if p.AllowWrite(saved) != nil {
		t.Fatal("saved must be allowed by default")
	}
	for _, tg := range []Target{bot, person, chanl, inv} {
		err := p.AllowWrite(tg)
		te, ok := err.(*toolerr.Error)
		if !ok || te.Code != toolerr.PolicyRefused || !strings.Contains(te.Message, FileName) || !strings.Contains(te.Message, "write_allow") {
			t.Fatalf("%+v: want policy_refused naming file, got %v", tg, err)
		}
	}
	err := p.AllowWrite(bot).(*toolerr.Error)
	if !strings.Contains(err.Message, `"@SomeBot"`) {
		t.Fatalf("refusal must give the exact line to add: %s", err.Message)
	}
	if e := p.AllowWrite(inv).(*toolerr.Error); !strings.Contains(e.Message, `"+AbCd"`) {
		t.Fatalf("invite suggestion: %s", e.Message)
	}
}

func TestBotsKeywordIsExplicit(t *testing.T) {
	p := load(t, `{"write_allow":["bots"]}`)
	if p.AllowWrite(bot) != nil || p.AllowWrite(person) == nil {
		t.Fatal("bots keyword must allow bots only")
	}
}

func TestStar(t *testing.T) {
	p := load(t, `{"write_allow":["*"]}`)
	for _, tg := range []Target{bot, person, chanl, inv, saved} {
		if p.AllowWrite(tg) != nil {
			t.Fatalf("* must allow %+v", tg)
		}
	}
}

func TestExplicitEntries(t *testing.T) {
	p := load(t, `{"write_allow":["@Alice","-1001234","+AbCd","me"]}`)
	if p.AllowWrite(person) != nil || p.AllowWrite(chanl) != nil || p.AllowWrite(inv) != nil {
		t.Fatal("listed entries must be allowed")
	}
	if p.AllowWrite(bot) == nil {
		t.Fatal("bots not listed -> refused when list given explicitly")
	}
	other := Target{Kind: KindUser, ID: 999, Username: "mallory"}
	if p.AllowWrite(other) == nil {
		t.Fatal("unlisted person allowed")
	}
	// A different invite hash is refused.
	if p.AllowWrite(Target{Kind: KindInvite, Invite: "zzz"}) == nil {
		t.Fatal("other invite allowed")
	}
}

func TestEmptyListDeniesEverything(t *testing.T) {
	p := load(t, `{"write_allow":[]}`)
	if p.AllowWrite(bot) == nil || p.AllowWrite(saved) == nil {
		t.Fatal("empty list must deny all")
	}
}

func TestBadFileRejected(t *testing.T) {
	h := home.Home{Dir: t.TempDir()}
	os.WriteFile(h.Path(FileName), []byte(`{"write_alow":["*"]}`), 0o600)
	if _, err := Load(h); err == nil {
		t.Fatal("typo'd key accepted")
	}
	os.WriteFile(h.Path(FileName), []byte(`{"write_allow":["*"]}`), 0o666)
	os.Chmod(h.Path(FileName), 0o666)
	if _, err := Load(h); err == nil {
		t.Fatal("world-writable policy accepted")
	}
}

func TestLimits(t *testing.T) {
	p := load(t, `{"max_new_recipients_per_day":3,"flood_wait_cap_seconds":5}`)
	if p.MaxRecipients() != 3 || p.FloodCapSeconds() != 5 {
		t.Fatal("limits not read")
	}
	if load(t, "").MaxRecipients() != 10 {
		t.Fatal("default cap")
	}
}
