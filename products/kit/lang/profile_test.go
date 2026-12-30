package lang_test

import (
	"context"
	"testing"
	"testing/fstest"

	"github.com/mrjvadi/products/kit/lang"
)

type profiles struct {
	long, short map[string]string
	writes      int
}

func (p *profiles) GetMyDescription(_ context.Context, c string) (string, error) {
	return p.long[c], nil
}
func (p *profiles) GetMyShortDescription(_ context.Context, c string) (string, error) {
	return p.short[c], nil
}

func (p *profiles) SetMyDescription(_ context.Context, c, t string) error {
	p.writes++
	p.long[c] = t
	return nil
}

func (p *profiles) SetMyShortDescription(_ context.Context, c, t string) error {
	p.writes++
	p.short[c] = t
	return nil
}

func TestTheProfileIsWrittenPerLanguageAndNeverOverTheOwners(t *testing.T) {
	bundle, err := lang.New(nil, fstest.MapFS{
		"fa.json": {Data: []byte(`{"messages":{"p.long":"معرفی","p.short":"کوتاه","p.short.was":"قبلی"}}`)},
		"en.json": {Data: []byte(`{"messages":{"p.long":"About","p.short":"Short"}}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, s := t.Context(), &settings{rows: map[string]string{}}
	bot, err := lang.NewBot(ctx, bundle, s, lang.BotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	api := &profiles{long: map[string]string{"": "written in BotFather"}, short: map[string]string{"": "قبلی"}}
	words := lang.Profile{Description: "p.long", Short: "p.short"}
	if err := bot.SetProfile(ctx, api, nil, words); err != nil {
		t.Fatal(err)
	}
	if api.long[""] != "written in BotFather" || api.short[""] != "کوتاه" || api.writes != 1 {
		t.Fatal(api)
	}
	if err := bot.SetProfile(ctx, api, bundle.Languages(), words); err != nil {
		t.Fatal(err)
	}
	if api.short["en"] != "Short" || api.short["fa"] != "کوتاه" || api.long["en"] != "About" {
		t.Fatal(api)
	}
	// users stop choosing: the per-language ones are removed
	if err := bot.SetProfile(ctx, api, nil, words); err != nil {
		t.Fatal(err)
	}
	if api.short["en"] != "" || api.short[""] != "کوتاه" || api.long[""] != "written in BotFather" {
		t.Fatal(api)
	}
	if err := bot.Set(ctx, "en"); err != nil {
		t.Fatal(err)
	}
	if err := bot.SetProfile(ctx, api, nil, words); err != nil || api.short[""] != "Short" {
		t.Fatal(err, api)
	}
}
