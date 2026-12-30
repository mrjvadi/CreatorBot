package forcejoin_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/forcejoin"
	"github.com/mrjvadi/products/kit/joinlink"
	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
)

const schemaSQL = `do $$ begin
	if not exists (select 1 from pg_roles where rolname = 'fjtest_app') then create role fjtest_app nologin; end if;
end $$;
create or replace function fjtest_current_instance() returns text language sql stable as $$
	select nullif(current_setting('fjtest.instance', true), '') $$;
create table locks (
	instance_id text not null default fjtest_current_instance(), id bigint generated always as identity,
	chat_id bigint, title text not null default '', url text not null default '' check (url = '' or url ~ '^(https://|tg://)[^ ]+$'),
	active boolean not null default true, position integer not null default 0, created_at timestamptz not null default now(),
	link_source text not null default 'own', kind text not null default 'chat', mode text not null default 'mandatory',
	join_request boolean not null default false, request_url text not null default '', member_cap integer,
	cap_from timestamptz not null default now(), off_reason text not null default '',
	primary key (instance_id, id), unique (instance_id, chat_id));
create table join_requests (
	instance_id text not null default fjtest_current_instance(), chat_id bigint not null, telegram_id bigint not null,
	requested_at timestamptz not null, joined boolean not null default false, primary key (instance_id, chat_id, telegram_id));
do $$ declare t text; begin foreach t in array array['locks','join_requests'] loop
	execute format('alter table %I enable row level security', t);
	execute format('alter table %I force row level security', t);
	execute format('create policy %I on %I using (instance_id = fjtest_current_instance()) with check (instance_id = fjtest_current_instance())', t || '_tenant', t);
	execute format('grant select, insert, update, delete on %I to fjtest_app', t);
end loop; end $$;`

var schema = forcejoin.Schema{Table: "locks", Source: "link_source", Position: "position", Kind: "kind", Mode: "mode",
	JoinRequest: "join_request", RequestURL: "request_url", MemberCap: "member_cap", CapFrom: "cap_from", OffReason: "off_reason"}

func newDB(t *testing.T) testdb.DB {
	return testdb.New(t, testdb.Spec{Product: "fjtest", EnvOwner: "KIT_MIGRATE_TEST_DSN", AppRole: "fjtest_app",
		FS: fstest.MapFS{"0001_locks.sql": {Data: []byte(schemaSQL)}}})
}

func pool(t *testing.T, db testdb.DB, inst string) *pgxpool.Pool {
	t.Helper()
	p, err := pgstore.Open(context.Background(), db.AppDSN, pgstore.Tenant{
		Setting: "fjtest.instance", IdentityFunc: "fjtest_current_instance()", ID: inst, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func open(t *testing.T, p *pgxpool.Pool) *forcejoin.Store {
	t.Helper()
	s, err := forcejoin.NewStore(p, schema)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestStoreKeepsLocksPerTenant(t *testing.T) {
	ctx := context.Background()
	db := newDB(t)
	a, b := open(t, pool(t, db, "inst_A")), open(t, pool(t, db, "inst_B"))
	first, err := a.Add(ctx, forcejoin.Lock{ChatID: -1, Title: "One", Active: true, MemberCap: 5})
	if err != nil || first.Mode != forcejoin.Mandatory || first.MemberCap != 5 {
		t.Fatal(first, err)
	}
	link, err := a.Add(ctx, forcejoin.Lock{Kind: forcejoin.KindLink, Mode: forcejoin.Optional, URL: "https://example.org", Active: true})
	if err != nil || link.Position != first.Position+1 || link.ChatID != 0 {
		t.Fatal(link, err)
	}
	if _, err := a.Add(ctx, forcejoin.Lock{ChatID: -1}); !errors.Is(err, pgstore.ErrConflict) {
		t.Fatal(err)
	}
	// another tenant sees, changes and deletes nothing
	if ls, err := b.Locks(ctx); err != nil || len(ls) != 0 {
		t.Fatal(ls, err)
	}
	off := false
	if _, err := b.Patch(ctx, first.ID, forcejoin.Patch{Active: &off}); !errors.Is(err, pgstore.ErrNotFound) {
		t.Fatal(err)
	}
	if err := b.Delete(ctx, first.ID); !errors.Is(err, pgstore.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := b.Add(ctx, forcejoin.Lock{ChatID: -1, Active: true}); err != nil {
		t.Fatal("the same chat in another bot", err)
	}
	got, err := a.Patch(ctx, first.ID, forcejoin.Patch{Active: &off, ResetProgress: true})
	if err != nil || got.Active || got.Title != "One" || got.CapFrom.Before(first.CapFrom) {
		t.Fatal(got, err)
	}
}

func TestAProductsCheckRefusesAChange(t *testing.T) {
	ctx := context.Background()
	s := open(t, pool(t, newDB(t), "inst_A"))
	l, err := s.Add(ctx, forcejoin.Lock{ChatID: -1})
	if err != nil {
		t.Fatal(err)
	}
	s.Check = func(context.Context, pgx.Tx, forcejoin.Lock, forcejoin.Patch) error {
		return forcejoin.Refusal("cap_reached")
	}
	on := true
	if _, err := s.Patch(ctx, l.ID, forcejoin.Patch{Active: &on}); !errors.Is(err, forcejoin.Refusal("cap_reached")) {
		t.Fatal(err)
	}
	if ls, _ := s.Locks(ctx); ls[0].Active {
		t.Fatal("a refused change was written")
	}
}

func TestNamesThatAreNotIdentifiersAreRefused(t *testing.T) {
	if _, err := forcejoin.NewStore(&pgxpool.Pool{}, forcejoin.Schema{Table: "locks; drop table x"}); err == nil {
		t.Fatal("accepted")
	}
	if _, err := forcejoin.NewRequestStore(&pgxpool.Pool{}, "a b"); err == nil {
		t.Fatal("accepted")
	}
}

func TestRequestStorePerTenant(t *testing.T) {
	ctx := context.Background()
	db := newDB(t)
	open := func(inst string) *forcejoin.RequestStore {
		s, err := forcejoin.NewRequestStore(pool(t, db, inst), "join_requests")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	a, b := open("inst_A"), open("inst_B")
	if err := a.AddJoinRequest(ctx, -1, user, time.Now()); err != nil {
		t.Fatal(err)
	}
	if ok, joined, err := a.JoinRequest(ctx, -1, user); !ok || joined || err != nil {
		t.Fatal(ok, joined, err)
	}
	if ok, _, err := b.JoinRequest(ctx, -1, user); ok || err != nil {
		t.Fatal("another tenant's request", err)
	}
	if err := a.MarkRequestJoined(ctx, -1, user); err != nil {
		t.Fatal(err)
	}
	if _, joined, _ := a.JoinRequest(ctx, -1, user); !joined {
		t.Fatal("not marked")
	}
	if err := a.DropJoinRequest(ctx, -1, user); err != nil {
		t.Fatal(err)
	}
	if ok, _, _ := a.JoinRequest(ctx, -1, user); ok {
		t.Fatal("not dropped")
	}
}

type api struct{}

func (api) GetChat(_ context.Context, ref string) (tg.Chat, error) {
	switch ref {
	case "@mine1", "-1":
		return tg.Chat{ID: -1, Type: "channel", Title: "Mine"}, nil
	case "@theirs":
		return tg.Chat{ID: -2, Type: "channel", Title: "Theirs", Username: "theirs"}, nil
	}
	return tg.Chat{}, &tg.APIError{Code: 400}
}
func (api) GetChatMember(_ context.Context, chat, _ int64) (tg.ChatMember, error) {
	if chat == -2 {
		return tg.ChatMember{Status: "member"}, nil
	}
	return tg.ChatMember{Status: "administrator", CanInviteUsers: true}, nil
}
func (api) CreateChatInviteLink(_ context.Context, chat int64, o tg.InviteLinkOpts) (tg.ChatInviteLink, error) {
	suffix := ""
	if o.CreatesJoinRequest {
		suffix = "req"
	}
	return tg.ChatInviteLink{InviteLink: "https://t.me/+inv" + strconv.FormatInt(-chat, 10) + suffix}, nil
}

func TestRoutes(t *testing.T) {
	s := open(t, pool(t, newDB(t), "inst_A"))
	mux := http.NewServeMux()
	svc := forcejoin.Service{Repo: s, Verifier: forcejoin.Verifier{API: api{}}, LinkName: "t",
		Supports: forcejoin.Supports{JoinRequests: true}}
	forcejoin.Routes(mux, forcejoin.HTTP{Service: svc, Allow: func(r *http.Request) bool { return r.Header.Get("X-Admin") != "" }})
	do := func(admin bool, method, path, body string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if admin {
			r.Header.Set("X-Admin", "1")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, _ := do(false, "POST", "/api/locks", `{"ref":"@mine1"}`); code != 403 {
		t.Fatal("anyone may add", code)
	}
	for body, want := range map[string]string{`{"ref":"@theirs"}`: "not_admin", `{"ref":"@gone1"}`: "no_chat",
		`{"ref":"x"}`: "invalid", `{"ref":"@mine1","member_cap":5}`: "invalid", `{"kind":"link","url":"https://a.b"}`: "invalid"} {
		if code, out := do(true, "POST", "/api/locks", body); code != 400 || out["error"] != want {
			t.Error(body, code, out)
		}
	}
	code, out := do(true, "POST", "/api/locks", `{"ref":"@mine1"}`)
	if code != 201 {
		t.Fatal(code, out)
	}
	path := "/api/locks/" + strconv.Itoa(int(out["lock"].(map[string]any)["id"].(float64)))
	if code, out := do(true, "PATCH", path, `{"join_request":true}`); code != 200 {
		t.Fatal(code, out)
	}
	ls, _ := s.Locks(context.Background())
	if ls[0].Source != joinlink.Bot || ls[0].RequestURL != "https://t.me/+inv1req" || !ls[0].JoinRequest {
		t.Fatalf("%+v", ls[0])
	}
	if code, out := do(true, "POST", path+"/check", ""); code != 200 || out["ok"] != true {
		t.Fatal(code, out)
	}
	if code, out := do(false, "GET", "/api/locks", ""); code != 200 || len(out["items"].([]any)) != 1 {
		t.Fatal(code, out)
	}
	if code, _ := do(true, "DELETE", path, ""); code != 200 {
		t.Fatal(code)
	}
}
