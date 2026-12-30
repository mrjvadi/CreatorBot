package lang

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
)

func entry(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

// third is a language that exists only as two files.
func third(t *testing.T) *Bundle {
	t.Helper()
	kitPart := fstest.MapFS{"locales/xx.json": entry(`{"meta": {"code":"xx","name":"Xxish","dir":"rtl","locale":"en",
		"calendar":"gregorian","digits":"","group":" ","decimal":",","complete":false},
		"messages": {"date.day":"{day}/{month}/{year}","month.gregorian.12":"XII"}}`)}
	product := fstest.MapFS{
		"lang/fa.json": entry(`{"messages":{"order.paid":"مبلغ {amount} رسید.","only.fa":"فقط",
			"days.left":{"other":"{count} روز مانده"}}}`),
		"lang/en.json": entry(`{"messages":{"order.paid":"{amount} received.",
			"days.left":{"one":"{count} day left","other":"{count} days left"}}}`),
		"lang/xx.json": entry(`{"messages":{"order.paid":"xx {amount}"}}`),
	}
	b, err := New(nil, kitPart, product)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestEveryCatalogueOfTheKitIsCompleteAndAgrees(t *testing.T) {
	if err := Kit().Check(); err != nil {
		t.Fatal(err)
	}
}

func TestAThirdLanguageNeedsOnlyFiles(t *testing.T) {
	b := third(t)
	codes := []string{}
	for _, l := range b.Languages() {
		codes = append(codes, l.Code)
	}
	if len(codes) != 3 || codes[0] != "fa" || codes[1] != "en" || codes[2] != "xx" {
		t.Fatal(codes)
	}
	p := b.Printer("xx")
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	for got, want := range map[string]string{
		p.T("order.paid", V{"amount": 1250}): "xx 1 250",
		p.Date(at):                           "22/XII/2026",
		p.T("days.left", V{"count": 2}):      "2 days left", // English first
		p.T("only.fa"):                       "فقط",         // then Persian
		p.T("nobody.has.it"):                 "…",           // never the key
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestPluralsAndNamedValuesFollowTheLanguage(t *testing.T) {
	b := third(t)
	en, fap := b.Printer("en"), b.Printer("fa")
	for got, want := range map[string]string{
		en.T("days.left", V{"count": 1}):                        "1 day left",
		en.T("days.left", V{"count": 0}):                        "0 days left",
		fap.T("days.left", V{"count": 1}):                       "1 روز مانده",
		en.T("order.paid", V{"amount": "{count} <b>"}):          "{count} <b> received.",
		en.Amount(-1250500, 3, "TON"):                           "-1,250.5 TON",
		en.Duration(26 * time.Hour):                             "1 day",
		en.Date(time.Date(2026, 12, 22, 22, 0, 0, 0, time.UTC)): "December 23, 2026",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestPersianIsWrittenExactlyAsBotkitWroteIt(t *testing.T) {
	p := Kit().Printer("fa")
	now := time.Date(2026, 12, 23, 9, 5, 0, 0, time.UTC)
	offsets := []time.Duration{0, 30 * time.Second, 5 * time.Minute, 3 * time.Hour, 25 * time.Hour, 49 * time.Hour,
		12 * 24 * time.Hour, 45 * 24 * time.Hour, 400 * 24 * time.Hour, 900 * 24 * time.Hour}
	for _, d := range offsets {
		for _, at := range []time.Time{now.Add(d), now.Add(-d)} {
			for name, pair := range map[string][2]string{
				"date":     {p.Date(at), fa.Date(at)},
				"datetime": {p.DateTime(at), fa.DateTime(at)},
				"short":    {p.ShortDateTime(at), fa.ShortDateTime(at)},
				"relative": {p.Relative(at, now), fa.Relative(at, now)},
				"duration": {p.Duration(at.Sub(now)), fa.Duration(at.Sub(now))},
			} {
				if pair[0] != pair[1] {
					t.Errorf("%s %v: %q, was %q", name, at, pair[0], pair[1])
				}
			}
		}
	}
	for _, n := range []int64{0, 7, 1000, -1234567} {
		if p.Int(n) != fa.Int(n) || p.Amount(n, 3, "TON") != fa.Amount(n, 3, "TON") {
			t.Errorf("%d: %q %q", n, p.Int(n), p.Amount(n, 3, "TON"))
		}
	}
}

func TestTheKitsOwnWordsPassTheCopyCheck(t *testing.T) {
	if found := Kit().Review(); len(found) != 0 {
		t.Fatal(found)
	}
}

func TestBadCataloguesAreRefused(t *testing.T) {
	for name, files := range map[string]fstest.MapFS{
		"no meta":   {"zz.json": entry(`{"messages":{"a":"b"}}`)},
		"duplicate": {"fa.json": entry(`{"messages":{"date.day":"x"}}`)},
		"no other":  {"fa.json": entry(`{"messages":{"a":{"one":"x"}}}`)},
	} {
		if _, err := New(nil, files); err == nil {
			t.Error(name, "was accepted")
		}
	}
	b, err := New(nil, fstest.MapFS{"fa.json": entry(`{"messages":{"a":"{x}"}}`), "en.json": entry(`{"messages":{"a":"{y}","b":"z"}}`)})
	if err != nil || b.Check() == nil {
		t.Fatal("a missing key and different values pass", err)
	}
}

// The panel keeps its own copy of the facts (webkit cannot read the Go module
// in every build): adding a language is a file in both places.
func TestThePanelKnowsTheSameLanguages(t *testing.T) {
	const dir = "../../webkit/src/i18n/lang"
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Skip("no web kit beside this module")
	}
	web := map[string]Lang{}
	for _, f := range files {
		raw, err := os.ReadFile(filepath.Join(dir, f.Name()))
		var l Lang
		if err == nil {
			err = json.Unmarshal(raw, &l)
		}
		if err != nil {
			t.Fatal(err)
		}
		web[l.Code] = l
	}
	for _, l := range Kit().Languages() {
		w := web[l.Code]
		if w.Name != l.Name || w.Dir != l.Dir || w.Locale != l.Locale || w.Calendar != l.Calendar {
			t.Errorf("%s: panel %+v, bot %+v", l.Code, w, l)
		}
		delete(web, l.Code)
	}
	if len(web) != 0 {
		t.Error("only the panel has", web)
	}
}
