package lang_test

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/lang"
	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
)

type settings struct {
	mu   sync.Mutex
	rows map[string]string
}

func (s *settings) Settings(context.Context) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.rows), nil
}

func (s *settings) SetSetting(_ context.Context, k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows[k] = v
	return nil
}

type users map[int64]string

func (u users) UserLang(_ context.Context, id int64) (string, error) { return u[id], nil }
func (u users) SetUserLang(_ context.Context, id int64, c string) error {
	u[id] = c
	return nil
}

func newBot(t *testing.T, s *settings, o lang.BotOptions) *lang.Bot {
	t.Helper()
	b, err := lang.NewBot(t.Context(), lang.Kit(), s, o)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBOTLANGIsOnlyTheFirstValue(t *testing.T) {
	ctx, s := t.Context(), &settings{rows: map[string]string{}}
	if got := newBot(t, s, lang.BotOptions{}).Code(ctx); got != "fa" {
		t.Fatal("a bot without BOT_LANG speaks", got)
	}
	if got := newBot(t, s, lang.BotOptions{Env: "EN"}).Code(ctx); got != "en" || s.rows[lang.SettingKey] != "en" {
		t.Fatal(got, s.rows)
	}
	if got := newBot(t, s, lang.BotOptions{Env: "fa"}).Code(ctx); got != "en" {
		t.Fatal("the stored setting wins over BOT_LANG:", got)
	}
	if got := newBot(t, &settings{rows: map[string]string{}}, lang.BotOptions{Env: "zz"}).Code(ctx); got != "fa" {
		t.Fatal("an unknown BOT_LANG:", got)
	}
}

func TestAChangeTakesEffectWithoutARestart(t *testing.T) {
	ctx, s := t.Context(), &settings{rows: map[string]string{}}
	now := time.Now()
	changed := 0
	b := newBot(t, s, lang.BotOptions{Now: func() time.Time { return now }, Changed: func(context.Context) { changed++ }})
	if err := b.Set(ctx, "en"); err != nil || b.Code(ctx) != "en" || changed != 1 {
		t.Fatal(err, b.Code(ctx), changed)
	}
	if err := b.Set(ctx, "zz"); !errors.Is(err, lang.ErrUnknown) {
		t.Fatal(err)
	}
	s.rows[lang.SettingKey] = "fa" // another writer
	now = now.Add(6 * time.Second)
	if b.Code(ctx) != "fa" {
		t.Fatal("a stored change is not read")
	}
}

func TestAUsersChoiceCountsOnlyWhileOnAndAllowed(t *testing.T) {
	ctx := t.Context()
	b, u := newBot(t, &settings{rows: map[string]string{}}, lang.BotOptions{}), users{}
	if err := b.Choose(ctx, u, 1, "en"); err != nil {
		t.Fatal(err)
	}
	if b.For(ctx, u, true, 1) != "en" || b.For(ctx, u, false, 1) != "fa" || b.For(ctx, u, true, 2) != "fa" {
		t.Fatal(b.For(ctx, u, true, 1))
	}
	if code, ok := b.Suggest(ctx, "en-GB"); !ok || code != "en" {
		t.Fatal(code, ok)
	}
	if err := b.SetAllowed(ctx, []string{"fa"}); err != nil {
		t.Fatal(err)
	}
	if b.For(ctx, u, true, 1) != "fa" || !errors.Is(b.Choose(ctx, u, 1, "en"), lang.ErrUnknown) {
		t.Fatal("a language no longer allowed still counts")
	}
}

type calls []string

func (c *calls) SetMyCommandsLang(_ context.Context, s tg.BotCommandScope, code string, cmds []tg.BotCommand) error {
	*c = append(*c, "set "+s.Type+" "+code+" "+cmds[0].Description)
	return nil
}

func (c *calls) DeleteMyCommandsLang(_ context.Context, s tg.BotCommandScope, code string) error {
	*c = append(*c, "delete "+s.Type+" "+code)
	return nil
}

func TestCommandListsFollowTheBotAndTheUsersChoice(t *testing.T) {
	ctx := t.Context()
	bundle, err := lang.New(nil, fstest.MapFS{"fa.json": {Data: []byte(`{"messages":{"cmd.help":"راهنما"}}`)},
		"en.json": {Data: []byte(`{"messages":{"cmd.help":"Help"}}`)}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := lang.NewBot(ctx, bundle, &settings{rows: map[string]string{}}, lang.BotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cmds := []lang.Command{{Name: "help", Key: "cmd.help"}}
	var off, on calls
	if err := b.SetCommands(ctx, &off, nil, cmds); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(off, calls{"set default  راهنما", "delete default fa", "delete default en"}) {
		t.Fatal(off)
	}
	if err := b.SetCommands(ctx, &on, bundle.Languages(), cmds); err != nil {
		t.Fatal(err)
	}
	if err := b.SetUserCommands(ctx, &on, 5, "en", cmds); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(on, calls{"set default  راهنما", "set default fa راهنما", "set default en Help", "set chat  Help"}) {
		t.Fatal(on)
	}
}

func TestTheLanguageAPI(t *testing.T) {
	s := &settings{rows: map[string]string{}}
	b := newBot(t, s, lang.BotOptions{})
	mux := http.NewServeMux()
	var audited []string
	allow := true
	if err := b.Routes(mux, lang.Access{Can: func(*http.Request) bool { return allow },
		Audit: func(_ *http.Request, k, v string) { audited = append(audited, k+"="+v) }}); err != nil {
		t.Fatal(err)
	}
	do := func(method, body string) (int, string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/api/lang", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	if code, body := do("PUT", `{"lang":"en","allowed":["en"]}`); code != 200 || !strings.Contains(body, `"lang":"en"`) {
		t.Fatal(code, body)
	}
	if code, _ := do("PUT", `{"lang":"zz"}`); code != 400 || len(audited) != 1 {
		t.Fatal(code, audited)
	}
	allow = false
	if code, _ := do("GET", ""); code != 403 {
		t.Fatal(code)
	}
}

func TestUsersChoicesAreKeptPerInstance(t *testing.T) {
	sql := `do $$ begin
	if not exists (select 1 from pg_roles where rolname = 'langtest_app') then create role langtest_app nologin; end if;
end $$;
create or replace function langtest_current_instance() returns text language sql stable as $$
	select nullif(current_setting('langtest.instance', true), '') $$;
` + lang.UsersSQL("langtest_current_instance", "langtest_app")
	db := testdb.New(t, testdb.Spec{Product: "langtest", EnvOwner: "KIT_MIGRATE_TEST_DSN", AppRole: "langtest_app",
		FS: fstest.MapFS{"0001_lang.sql": {Data: []byte(sql)}}})
	of := func(instance string) lang.PGUsers {
		pool, err := pgstore.Open(context.Background(), db.AppDSN, pgstore.Tenant{
			Setting: "langtest.instance", IdentityFunc: "langtest_current_instance()", ID: instance, MaxConns: 2})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		return lang.PGUsers{Pool: pool}
	}
	ctx, a, b := t.Context(), of("a"), of("b")
	if err := errors.Join(a.SetUserLang(ctx, 1, "en"), a.SetUserLang(ctx, 1, "fa"), b.SetUserLang(ctx, 1, "en")); err != nil {
		t.Fatal(err)
	}
	if err := b.SetUserLang(ctx, 1, ""); err != nil {
		t.Fatal(err)
	}
	got, err := a.UserLang(ctx, 1)
	other, err2 := b.UserLang(ctx, 1)
	if got != "fa" || other != "" || errors.Join(err, err2) != nil {
		t.Fatal(got, other, err, err2)
	}
}
