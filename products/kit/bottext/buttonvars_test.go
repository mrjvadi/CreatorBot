package bottext

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mrjvadi/products/kit/copycheck"
	"github.com/mrjvadi/products/kit/lang"
)

func TestATextNamesItsButtonsAsTheyAreNow(t *testing.T) {
	reg := Registry{Start: "s", Texts: []Text{{Key: "t", Group: "g", Title: "t", When: "w", Default: "tap «{btn_go}» or «{btn_far}»", Buttons: []string{"btn.far"}}},
		Screens: []Screen{
			{ID: "s", Text: "t", Rows: [][]Button{{{Key: "btn.go", Default: "✅ Go on"}}}},
			{ID: "o", Text: "t", Rows: [][]Button{{{Key: "btn.far", Default: "Far"}}}},
		}}
	store := NewMemStore(time.Now)
	book, err := New(reg, store, Options{Shown: func(_ context.Context, key string) bool { return key != "btn.far" }})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	got, err := book.Render(ctx, "t", nil)
	if err != nil || got.HTML != "tap «Go on» or «Far»" {
		t.Fatal(got, err)
	}
	mine := "🔥 Jump"
	if _, err := store.Save(ctx, 1, 0, map[string]Override{"btn.go": {Value: &mine}}); err != nil {
		t.Fatal(err)
	}
	book.Forget()
	if got, _ := book.Render(ctx, "t", nil); got.HTML != "tap «Jump» or «Far»" {
		t.Fatal(got)
	}
	v := book.demo(ctx, book.home.view(Snapshot{}, nil, ""))
	if len(v.Screens[0].Rows) != 1 || len(v.Screens[1].Rows) != 0 || len(v.Buttons) != 2 {
		t.Fatal(v.Screens, v.Buttons)
	}
	reg.Texts[0].Default = "tap «Go on»"
	found := Review(reg, lang.Kit(), "")
	if !slices.ContainsFunc(found, func(f copycheck.Finding) bool { return f.Rule == copycheck.RuleButtonName }) {
		t.Fatal(found)
	}
}
