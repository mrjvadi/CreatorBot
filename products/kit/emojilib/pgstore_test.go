package emojilib_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/emojilib"
	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
)

func newDB(t *testing.T) testdb.DB {
	t.Helper()
	sql := `do $$ begin
	if not exists (select 1 from pg_roles where rolname = 'emojitest_app') then create role emojitest_app nologin; end if;
end $$;
create or replace function emojitest_current_instance() returns text language sql stable as $$
	select nullif(current_setting('emojitest.instance', true), '') $$;
` + emojilib.SchemaSQL("emojitest_current_instance", "emojitest_app")
	return testdb.New(t, testdb.Spec{Product: "emojitest", EnvOwner: "KIT_MIGRATE_TEST_DSN", AppRole: "emojitest_app",
		FS: fstest.MapFS{"0001_emoji.sql": {Data: []byte(sql)}}})
}

func tenant(t *testing.T, db testdb.DB, instance string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgstore.Open(context.Background(), db.AppDSN, pgstore.Tenant{
		Setting: "emojitest.instance", IdentityFunc: "emojitest_current_instance()", ID: instance, MaxConns: 8})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func item(n int) emojilib.Emoji {
	return emojilib.Emoji{ID: fmt.Sprint(5_000_000_000_000 + n), Alt: "🔥", Kind: emojilib.KindVideo, Source: emojilib.FromMessage, AddedBy: 7_000_000_001}
}

func TestTheSchemaOfTheMigrationMatchesWhatTheStoreExpects(t *testing.T) {
	emojilib.AssertSchema(t, tenant(t, newDB(t), "a"))
}

func TestOneBotNeverSeesOrRemovesAnotherBotsEmoji(t *testing.T) {
	db := newDB(t)
	a := emojilib.PGStore{Pool: tenant(t, db, "a")}
	b := emojilib.PGStore{Pool: tenant(t, db, "b")}
	ctx := context.Background()
	if n, err := a.Add(ctx, []emojilib.Emoji{item(1)}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if got, err := b.List(ctx); err != nil || len(got) != 0 {
		t.Fatalf("b sees a's emoji: %v %v", got, err)
	}
	if err := b.Remove(ctx, item(1).ID); !errors.Is(err, emojilib.ErrNotFound) {
		t.Fatalf("b removed a's emoji: %v", err)
	}
	// The same id is kept separately by each bot.
	if n, err := b.Add(ctx, []emojilib.Emoji{item(1)}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if got, err := a.List(ctx); err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
}

func TestAnEmojiIsKeptOnceAndTheLibraryStaysBounded(t *testing.T) {
	s := emojilib.PGStore{Pool: tenant(t, newDB(t), "a")}
	ctx := context.Background()
	var wg sync.WaitGroup
	added := make(chan int, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, err := s.Add(ctx, []emojilib.Emoji{item(1), item(2)})
			if err != nil {
				t.Error(err)
			}
			added <- n
		}()
	}
	wg.Wait()
	close(added)
	total := 0
	for n := range added {
		total += n
	}
	if total != 2 {
		t.Fatalf("kept %d times, want 2", total)
	}
	many := make([]emojilib.Emoji, emojilib.MaxKept+5)
	for i := range many {
		many[i] = item(100 + i)
	}
	if n, err := s.Add(ctx, many); err != nil || n != emojilib.MaxKept-2 {
		t.Fatal(n, err)
	}
	if got, err := s.List(ctx); err != nil || len(got) != emojilib.MaxKept {
		t.Fatal(len(got), err)
	}
	if !strings.Contains(emojilib.SchemaSQL("f", "r"), "force row level security") {
		t.Fatal("row level security is not forced")
	}
}
