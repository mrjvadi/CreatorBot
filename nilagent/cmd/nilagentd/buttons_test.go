package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"
	kitlang "github.com/mrjvadi/products/kit/lang"
	"github.com/mrjvadi/products/kit/panelapi"

	"github.com/mrjvadi/nilagent/internal/lang"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/testdb"
)

func TestAnOperatorArrangesTheMenusOfTheAgent(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	words, err := lang.New(quiet)
	if err != nil {
		t.Fatal(err)
	}
	a, err := newArranged(st, words, func(context.Context) (settings.Settings, error) { return settings.Default("m"), nil }, quiet)
	if err != nil {
		t.Fatal(err)
	}
	m := http.NewServeMux()
	if err := a.routes(m); err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string) (int, string) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		m.ServeHTTP(w, panelapi.With(req, int64(3000000001)))
		return w.Code, w.Body.String()
	}
	version := 0
	save := func(changes string) {
		t.Helper()
		if code, out := call("PUT", "/api/texts", `{"version":`+strconv.Itoa(version)+`,"changes":[`+changes+`]}`); code != http.StatusOK {
			t.Fatal(code, out)
		}
		version++
	}
	if code, out := call("GET", "/api/texts", ""); code != http.StatusOK || !strings.Contains(out, "group.tone") {
		t.Fatal(code, out)
	}
	save(`{"key":"group.tone","value":"حالت"},{"key":"settings.short","value":"خیلی کوتاه"}`)
	fa := kitlang.With(ctx, "fa")
	one := func(c context.Context, screen, label, data string) string {
		rows := a.Arrange(c, screen, [][]tg.InlineKeyboardButton{{{Text: label, CallbackData: data}}})
		return rows[0][0].Text
	}
	// the value the bot fills in stays on the operator's label
	built := words.Printer("fa").T("group.tone", kitlang.V{"value": "دوستانه"})
	if got := one(fa, "group", built, "g:tone"); !strings.Contains(got, "حالت") || !strings.Contains(got, "دوستانه") {
		t.Fatalf("%q from %q", got, built)
	}
	// the editor shows the value's place by name; kept in a new label it works
	save(`{"key":"group.tone","value":"حالت ({value})"}`)
	a.refresh(ctx)
	if got := one(fa, "group", built, "g:tone"); !strings.Contains(got, "(دوستانه)") {
		t.Fatalf("%q", got)
	}
	// and so does the mark of the choice in force
	if got := one(fa, "settings", "✅ "+words.Printer("fa").T("length.short"), "len:short"); !strings.Contains(got, "✅ خیلی کوتاه") {
		t.Fatalf("%q", got)
	}
	// another language is not renamed by it
	en := words.Printer("en").T("length.short")
	if got := one(kitlang.With(ctx, "en"), "settings", en, "len:short"); got != en {
		t.Fatalf("%q", got)
	}
	code, out := call("GET", "/api/texts/settings.short/history", "")
	if code != http.StatusOK || !strings.Contains(out, "3000000001") {
		t.Fatal("who changed it", code, out)
	}
}
