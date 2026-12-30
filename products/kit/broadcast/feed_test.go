package broadcast_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/broadcast"
	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
)

var errFeedInvalid, errFeedNotFound = errors.New("invalid"), errors.New("not found")

const feedSchema = `
do $$ begin if not exists (select 1 from pg_roles where rolname = 'feedtest_app') then create role feedtest_app nologin; end if; end $$;
create or replace function feedtest_instance() returns text language sql stable as $$ select nullif(current_setting('feedtest.instance', true), '') $$;
create table users (instance_id text not null default feedtest_instance(), telegram_id bigint not null, primary key (instance_id, telegram_id));
create table broadcasts (instance_id text not null default feedtest_instance(), id bigint generated always as identity,
    kind text not null default 'text', text text not null default '', button_title text not null default '',
    button_url text not null default '', auto_delete_after_s integer not null default 0, pin boolean not null default false,
    parse_html boolean not null default false, src_chat_id bigint, src_message_id bigint, code_id text,
    status text not null default 'queued' check (status in ('awaiting','ready','queued','running','done','cancelled','failed')),
    created_by bigint not null, created_at timestamptz not null default now(), started_at timestamptz, finished_at timestamptz,
    total integer not null default 0, sent integer not null default 0, failed integer not null default 0,
    blocked integer not null default 0, cursor bigint not null default 0, in_flight bigint, paused_at timestamptz,
    delete_requested_at timestamptz, limited_until timestamptz, last_error text not null default '',
    notify_chat bigint, notify_message bigint, primary key (instance_id, id));
create table broadcast_messages (instance_id text not null default feedtest_instance(), broadcast_id bigint not null,
    telegram_id bigint not null, message_id bigint not null, sent_at timestamptz not null default now(),
    delete_at timestamptz, deleted_at timestamptz, primary key (instance_id, broadcast_id, telegram_id, message_id),
    foreign key (instance_id, broadcast_id) references broadcasts (instance_id, id) on delete cascade);
do $$ declare t text; begin
  foreach t in array array['users','broadcasts','broadcast_messages'] loop
    execute format('alter table %I enable row level security', t);
    execute format('alter table %I force row level security', t);
    execute format('create policy %I on %I using (instance_id = feedtest_instance()) with check (instance_id = feedtest_instance())', t || '_t', t);
    execute format('grant select, insert, update, delete on %I to feedtest_app', t);
  end loop; end $$;
grant usage on all sequences in schema public to feedtest_app;
`

func feeds(t *testing.T) func(instance string, users ...int64) *broadcast.Feed {
	db := testdb.New(t, testdb.Spec{Product: "feedtest", EnvOwner: "KIT_MIGRATE_TEST_DSN", AppRole: "feedtest_app",
		FS: fstest.MapFS{"0001_feed.sql": {Data: []byte(feedSchema)}}})
	return func(instance string, users ...int64) *broadcast.Feed {
		pool := feedPool(t, db.AppDSN, instance)
		for _, u := range users {
			if _, err := pool.Exec(context.Background(), `insert into users (telegram_id) values ($1)`, u); err != nil {
				t.Fatal(err)
			}
		}
		return broadcast.NewFeed(broadcast.FeedConfig{DB: pool, Recipients: `select telegram_id from users`,
			Invalid: errFeedInvalid, NotFound: errFeedNotFound})
	}
}

func feedPool(t *testing.T, dsn, instance string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgstore.Open(context.Background(), dsn, pgstore.Tenant{
		Setting: "feedtest.instance", IdentityFunc: "feedtest_instance()", ID: instance, MaxConns: 8})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func post(t *testing.T, f *broadcast.Feed) broadcast.Post {
	t.Helper()
	p, err := f.CreateBroadcast(context.Background(), broadcast.Post{Text: "hello", CreatedBy: 1})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// take starts the post and claims until nobody is left or max people.
func take(t *testing.T, f *broadcast.Feed, id int64, max int) []int64 {
	t.Helper()
	ctx, q := context.Background(), f.Queue()
	if _, _, err := q.Running(ctx); err != nil {
		t.Fatal(err)
	}
	var out []int64
	for len(out) < max {
		user, ok, err := q.Claim(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		out = append(out, user)
		if err := q.Settle(ctx, id, user, broadcast.Sent); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestAFeedNeverGivesOnePersonToTwoRunners(t *testing.T) {
	users := []int64{11, 12, 13, 14, 15, 16, 17, 18, 19, 20}
	f := feeds(t)("inst_A", users...)
	p := post(t, f)
	ctx, q := context.Background(), f.Queue()
	if _, _, err := q.Running(ctx); err != nil {
		t.Fatal(err)
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		seen = map[int64]int{}
	)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				user, ok, err := q.Claim(ctx, p.ID)
				if err != nil || !ok {
					return
				}
				mu.Lock()
				seen[user]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	for _, u := range users {
		if seen[u] != 1 {
			t.Fatalf("person %d was claimed %d times: %v", u, seen[u], seen)
		}
	}
}

func TestAPersonClaimedBeforeACrashIsNotSentAgain(t *testing.T) {
	f := feeds(t)("inst_A", 11, 12)
	p := post(t, f)
	ctx, q := context.Background(), f.Queue()
	if _, _, err := q.Running(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := q.Claim(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := q.Recover(ctx, p.ID); err != nil || n != 1 {
		t.Fatalf("recover: %d %v", n, err)
	}
	if got := take(t, f, p.ID, 10); len(got) != 1 || got[0] != 12 {
		t.Fatalf("after the crash: %v", got)
	}
}

func TestAPausedPostIsStoredAsOneNoOlderReleaseSends(t *testing.T) {
	f := feeds(t)("inst_A", 11, 12)
	p := post(t, f)
	ctx := context.Background()
	take(t, f, p.ID, 1)
	if err := f.PauseBroadcast(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.Broadcast(ctx, p.ID); got.Status != broadcast.PostPaused || got.Draft() {
		t.Fatalf("paused: %+v", got)
	}
	// A new draft of the same admin must not replace it, and it is not one to confirm.
	if _, err := f.CreateBroadcast(ctx, broadcast.Post{Kind: broadcast.KindCopy, Status: broadcast.PostAwaiting, CreatedBy: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmBroadcast(ctx, p.ID); !errors.Is(err, errFeedNotFound) {
		t.Fatalf("a paused post was confirmed: %v", err)
	}
	if _, ok, _ := f.Queue().Running(ctx); ok {
		t.Fatal("a paused post runs")
	}
	if err := f.ResumeBroadcast(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if got := take(t, f, p.ID, 10); len(got) != 1 || got[0] != 12 {
		t.Fatalf("resumed to %v", got)
	}
}

func TestOneBotNeverSeesAnothersPosts(t *testing.T) {
	open := feeds(t)
	a, b := open("inst_A", 11), open("inst_B", 22)
	p := post(t, a)
	ctx := context.Background()
	if list, err := b.Broadcasts(ctx, 10); err != nil || len(list) != 0 {
		t.Fatalf("list: %v %v", list, err)
	}
	for name, err := range map[string]error{
		"read":   second(b.Broadcast(ctx, p.ID)),
		"cancel": b.CancelBroadcast(ctx, p.ID),
		"pause":  b.PauseBroadcast(ctx, p.ID),
		"delete": second(b.RequestBroadcastDelete(ctx, p.ID)),
	} {
		if !errors.Is(err, errFeedNotFound) {
			t.Errorf("%s of another bot's post: %v", name, err)
		}
	}
	if _, ok, _ := b.Queue().Running(ctx); ok {
		t.Fatal("another bot would send it")
	}
	if got := take(t, a, p.ID, 10); len(got) != 1 || got[0] != 11 {
		t.Fatalf("recipients: %v", got)
	}
}

func second[T any](_ T, err error) error { return err }

func TestThePanelRoutesFollowPermissionAndSwitch(t *testing.T) {
	f := feeds(t)("inst_A", 11)
	allowed, on := true, true
	mux := http.NewServeMux()
	broadcast.Panel{
		Store: f, Invalid: errFeedInvalid, NotFound: errFeedNotFound,
		Allow: func(w http.ResponseWriter, _ *http.Request) bool {
			if !allowed {
				w.WriteHeader(http.StatusForbidden)
			}
			return allowed
		},
		Actor:   func(*http.Request) int64 { return 1 },
		Enabled: func(context.Context) bool { return on },
		Reply: func(w http.ResponseWriter, status int, v any) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(v)
		},
		Fail: func(w http.ResponseWriter, status int, msg string) { http.Error(w, msg, status) },
		Decode: func(_ http.ResponseWriter, r *http.Request, v any) bool {
			return json.NewDecoder(r.Body).Decode(v) == nil
		},
	}.Routes(mux)
	call := func(method, path, body string) int {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w.Code
	}
	want := func(method, path, body string, code int) {
		t.Helper()
		if got := call(method, path, body); got != code {
			t.Errorf("%s %s: %d, want %d", method, path, got, code)
		}
	}
	want("POST", "/api/broadcasts", `{"text":"hi"}`, http.StatusCreated)
	want("POST", "/api/broadcasts/1/pause", "", http.StatusOK)
	want("POST", "/api/broadcasts/1/pause", "", http.StatusConflict)
	allowed = false
	for _, p := range []string{"", "/draft", "/1/cancel", "/1/confirm", "/1/delete-messages", "/1/pause", "/1/resume"} {
		want("POST", "/api/broadcasts"+p, `{}`, http.StatusForbidden)
	}
	want("GET", "/api/broadcasts", "", http.StatusOK)
	allowed, on = true, false
	for _, p := range []string{"", "/draft", "/1/confirm", "/1/resume"} {
		want("POST", "/api/broadcasts"+p, `{}`, http.StatusForbidden)
	}
	want("POST", "/api/broadcasts/1/cancel", "", http.StatusOK)
	want("POST", "/api/broadcasts", `{"kind":"code"}`, http.StatusForbidden)
}

// 201 bytes can be 51 characters: the cut must count what it cuts, and no cut
// may leave half a character for the database to refuse.
func TestLongTextIsCutByCharacters(t *testing.T) {
	f := feeds(t)("cut")
	ctx := context.Background()
	for i, preview := range []string{"a" + strings.Repeat("😀", 50), strings.Repeat("س", 150), strings.Repeat("ab", 150)} {
		admin := int64(100 + i)
		if _, err := f.CreateBroadcast(ctx, broadcast.Post{Kind: "copy", Status: "awaiting", CreatedBy: admin}); err != nil {
			t.Fatal(err)
		}
		p, err := f.AttachBroadcastSource(ctx, admin, admin, 7, preview)
		if err != nil {
			t.Fatal(err)
		}
		want := []rune(preview)
		if len(want) > 100 {
			want = want[:100]
		}
		if p.Text != string(want) {
			t.Fatalf("preview %d = %q", i, p.Text)
		}
		if err := f.FailBroadcast(ctx, p.ID, "x"+strings.Repeat("س", 300)); err != nil {
			t.Fatal(err)
		}
	}
}
