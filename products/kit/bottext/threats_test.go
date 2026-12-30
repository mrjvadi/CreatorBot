package bottext

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func payValues() Values { return Values{"amount": "100", "card": "6037"} }

// Template injection and reading secrets.
func TestATemplateHasNoEngineAndReachesOnlyDeclaredStrings(t *testing.T) {
	b := newBook(t, NewMemStore(time.Now), Options{})
	literal := "{.Token} {{.Env}} ${ HOME } {{ printf }} {balance.Secret} %s"
	if _, err := checkText(b.texts["welcome"], b.reg.vars(b.texts["welcome"]), literal); err != nil {
		t.Fatalf("punctuation is not a template: %v", err)
	}
	override(t, b.store, "welcome", literal)
	got := render(t, b, "welcome", Values{"token": "SECRET"})
	if strings.Contains(got.HTML, "SECRET") || !strings.Contains(got.HTML, "{.Token}") {
		t.Fatalf("%q", got.HTML)
	}
	for _, src := range []string{"{token}", "{Token}", "{card}"} {
		_, err := checkText(b.texts["welcome"], b.reg.vars(b.texts["welcome"]), src)
		if p, ok := asProblem(err); !ok || p.Code != CodeUnknownVar {
			t.Fatalf("%q: %v", src, err)
		}
	}
}

func TestAMisspelledValueSuggestsTheRightOne(t *testing.T) {
	b := newBook(t, NewMemStore(time.Now), Options{})
	_, err := checkText(b.texts["welcome"], b.reg.vars(b.texts["welcome"]), "سلام {firstname}")
	p, ok := asProblem(err)
	if !ok || p.Hint != "first_name" {
		t.Fatalf("%v", err)
	}
}

type keysFunc func(string) string

func (f keysFunc) Render(_ context.Context, s string) string { return f(s) }

// A user named like a placeholder, a service key or markup.
func TestAUserValueIsNeverReadAsTemplateOrMarkup(t *testing.T) {
	var asked []string
	keys := keysFunc(func(s string) string {
		asked = append(asked, s)
		return strings.ReplaceAll(s, "{{currency.btc}}", "<100> {card}")
	})
	b := newBook(t, NewMemStore(time.Now), Options{Keys: keys})
	override(t, b.store, "pay", "{first_name}: {amount} {card} {{currency.btc}}")
	for _, name := range []string{"{card}", "{{currency.btc}}", "<b>x</b>", "</a>", "&amp;", `"><a href="https://evil.io">`} {
		v := payValues()
		v["first_name"] = name
		got := render(t, b, "pay", v)
		if tags := telegramHTML(t, got.HTML); len(tags) != 0 {
			t.Fatalf("%q added entities %v", name, tags)
		}
		want := defang(name) + ": 100 6037 <100> {card}"
		if visible(got.HTML) != want {
			t.Fatalf("got %q want %q", visible(got.HTML), want)
		}
	}
	for _, q := range asked {
		if q != "{{currency.btc}}" {
			t.Fatalf("something but the owner's key was resolved: %q", q)
		}
	}
}

func TestAUsersNameCannotBecomeALinkMentionOrCommand(t *testing.T) {
	b := newBook(t, NewMemStore(time.Now), Options{})
	got := render(t, b, "welcome", Values{"first_name": "@spambot /ban evil.com http://x.io #ad $TON"})
	if autolinkRE.MatchString(visible(got.HTML)) {
		t.Fatalf("Telegram would link part of %q", visible(got.HTML))
	}
}

func TestSeveralServiceKeysAreAskedForOnce(t *testing.T) {
	calls := 0
	keys := keysFunc(func(s string) string {
		calls++
		return strings.NewReplacer("{{a}}", "1", "{{b.c}}", "2\nlines").Replace(s)
	})
	b := newBook(t, NewMemStore(time.Now), Options{Keys: keys})
	override(t, b.store, "welcome", "{{a}} {{b.c}} {{a}} {{unknown}}")
	got := render(t, b, "welcome", nil)
	if calls != 1 || got.HTML != "1 2\nlines 1 {{unknown}}" {
		t.Fatalf("%d %q", calls, got.HTML)
	}
}

// Stored XSS in the panel or demo: the panel gets data, never markup.
func TestThePreviewIsATreeOfDataNotMarkup(t *testing.T) {
	b := newBook(t, NewMemStore(time.Now), Options{})
	src := `<img src=x onerror=alert(1)><script>alert(1)</script><b onclick="x">y {first_name}`
	got := b.preview(nil, map[string]Override{"welcome": {Value: &src}}, PresetSymbols).Texts["welcome"]
	walk(got.Nodes, func(n *Node) {
		if n.Type == NodeEl {
			t.Fatalf("markup became an element: %+v", n)
		}
	})
	if got.Problem == nil && !strings.Contains(plain(got.Nodes), "<script>") {
		t.Fatalf("%+v", got)
	}
}

func TestThePanelNeverInsertsRawHTML(t *testing.T) {
	dir := filepath.Join("..", "..", "webkit", "src", "bottext")
	files, err := filepath.Glob(filepath.Join(dir, "*.ts*"))
	if err != nil {
		t.Fatal(err)
	}
	more, err := filepath.Glob(filepath.Join(dir, "*", "*.ts*"))
	if err != nil || len(files)+len(more) == 0 {
		t.Fatalf("no panel sources: %v", err)
	}
	for _, f := range append(files, more...) {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, banned := range []string{"dangerouslySetInnerHTML", "innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "href={"} {
			if strings.Contains(string(src), banned) {
				t.Errorf("%s uses %s", f, banned)
			}
		}
	}
}

// Phishing links.
func TestOnlyHTTPSLinksWithAPlainHostAreAccepted(t *testing.T) {
	for _, bad := range []string{
		"javascript:alert(1)", "JAVASCRIPT:alert(1)", "data:text/html,x", "tg://resolve?domain=x", "http://t.me/x",
		"https://user:pw@bank.ir/", "https://bank.ir@evil.io/", "https://{first_name}.io/", "https://evil.io/{card}",
		"https://bаnk.ir/", "https://evil.io\\@bank.ir", "https:///x", "https://localhost/", " https://x.io", "//x.io",
	} {
		_, err := Parse(`<a href="` + bad + `">ورود</a>`)
		if p, ok := asProblem(err); !ok || p.Code != CodeBadLink {
			t.Errorf("%q: %v", bad, err)
		}
	}
	nodes, err := Parse(`<a href="https://T.me/x?a=1&amp;b=2">کانال</a>`)
	if err != nil || nodes[0].Host != "t.me" || nodes[0].Href != "https://T.me/x?a=1&b=2" {
		t.Fatalf("%+v %v", nodes, err)
	}
}

// Text spoofing with bidi and zero-width characters.
func TestBidiAndZeroWidthCharactersAreStripped(t *testing.T) {
	bad := "\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069\u200e\u200f\u061c\u200b\u2060\ufeff\u00ad\u3164\x00\x07"
	if got := cleanValue("a" + bad + "b"); got != "ab" {
		t.Fatalf("value %q", got)
	}
	if got := cleanOwner("a" + bad + "b"); got != "ab" {
		t.Fatalf("owner %q", got)
	}
	nodes, err := Parse("a&#x202E;b&#8203;c")
	if err != nil || plain(nodes) != "abc" {
		t.Fatalf("%q %v", plain(nodes), err)
	}
}

func TestPersianAndEmojiJoinersSurvive(t *testing.T) {
	const family = "👨\u200d👩\u200d👧"
	const word = "می\u200cروم"
	if got := cleanValue(word + " " + family); got != word+" "+family {
		t.Fatalf("%q", got)
	}
	if got := cleanValue("a\u200db\u200c"); got != "ab" {
		t.Fatalf("a joiner outside emoji stays out of a value: %q", got)
	}
	if got := cleanValue("x\ny\tz"); got != "x y z" {
		t.Fatalf("a value is one line: %q", got)
	}
}

func TestAValueIsCappedWithoutSplittingACharacter(t *testing.T) {
	got := prepare(Var{Name: "n", Kind: KindCode, Max: 5}, "😀😀😀", false)
	if units(got) > 5 || got != "😀😀…" {
		t.Fatalf("%q", got)
	}
}

// CPU and memory abuse.
func TestHostileInputStaysCheap(t *testing.T) {
	for _, unit := range []string{"<", "<b>", "</b>", "{", "{{a.", "&#", `<a href="`, "<b ", "a{b}"} {
		src := strings.Repeat(unit, MaxSource/len(unit))
		start := time.Now()
		_, _ = Parse(src)
		if d := time.Since(start); d > time.Second {
			t.Errorf("%q: %v", unit, d)
		}
	}
	_, err := Parse(strings.Repeat("a", MaxSource+1))
	if p, ok := asProblem(err); !ok || p.Code != CodeTooBig {
		t.Fatalf("%v", err)
	}
	_, err = Parse(strings.Repeat("<b>", MaxDepth+1) + "x" + strings.Repeat("</b>", MaxDepth+1))
	if p, ok := asProblem(err); !ok || p.Code != CodeTooDeep {
		t.Fatalf("%v", err)
	}
}
