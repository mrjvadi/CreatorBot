package migrate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"net/url"
	"os"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

// These run on a real Postgres. KIT_MIGRATE_TEST_DSN is a superuser URL
// (any database, e.g. .../postgres); every test makes its own database and
// drops it, so the runs never see each other.
const envAdmin = "KIT_MIGRATE_TEST_DSN"

var lockKey = productv1.MigrateLockKey("kittest")

func newDB(t *testing.T) string {
	t.Helper()
	admin := os.Getenv(envAdmin)
	if admin == "" {
		t.Skip(envAdmin + " is not set")
	}
	name := fmt.Sprintf("migtest_%d_%d", time.Now().UnixNano()%1e9, rand.Intn(1e6))
	ctx := context.Background()
	c, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if _, err := c.Exec(ctx, "create database "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(ctx, admin)
		if err != nil {
			return
		}
		defer c.Close(ctx)
		_, _ = c.Exec(ctx, "drop database if exists "+name+" with (force)")
	})
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

// legacyThrough: the first two files carry their own begin/commit, like the
// ones the old psql loop applied.
const legacyThrough = 2

var baseFiles = map[string]string{
	"0001_base.sql":  "begin;\ncreate table codes (slug text primary key, title text);\nalter table codes enable row level security;\nalter table codes force row level security;\ncommit;",
	"0002_more.sql":  "begin;\ncreate table users (id int primary key);\ncommit;",
	"0003_extra.sql": "alter table codes add column extra text;",
}

// withFiles is the base files plus extra ones.
func withFiles(extra map[string]string) fs.FS {
	m := fstest.MapFS{}
	for n, f := range baseFiles {
		m[n] = &fstest.MapFile{Data: []byte(f)}
	}
	for n, s := range extra {
		m[n] = &fstest.MapFile{Data: []byte(s)}
	}
	return m
}

func runner(dsn string, fsys fs.FS) *Runner {
	return &Runner{DSN: dsn, LockKey: lockKey, LockTimeout: 5 * time.Second, FS: fsys, Product: "kittest", LegacyThrough: legacyThrough}
}

func query1[T any](t *testing.T, dsn, sql string) T {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	var v T
	if err := c.QueryRow(ctx, sql).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func recordedCount(t *testing.T, dsn string) int {
	return query1[int](t, dsn, `select count(*) from schema_migrations`)
}

func lockFree(t *testing.T, dsn string) bool {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	var got bool
	if err := c.QueryRow(ctx, `select pg_try_advisory_lock($1)`, lockKey).Scan(&got); err != nil {
		t.Fatal(err)
	}
	return got // the connection closing releases it
}

// numReal is how many base files there are; the fixtures below are numbered
// 9001+.
const numReal = 3

const add15 = `alter table codes add column note text;`

func TestFreshDatabase(t *testing.T) {
	dsn := newDB(t)
	r := runner(dsn, withFiles(map[string]string{"9001_note.sql": add15}))
	res, err := r.Up(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Applied) != numReal+1 || res.AtVersion != "9001_note" {
		t.Fatalf("applied %d, at %q", len(res.Applied), res.AtVersion)
	}
	if !query1[bool](t, dsn, `select exists (select 1 from information_schema.columns where table_name='codes' and column_name='note')`) {
		t.Fatal("9001 did not run")
	}
	// the legacy files really ran: RLS is on.
	if !query1[bool](t, dsn, `select relforcerowsecurity from pg_class where relname='codes'`) {
		t.Fatal("0001 did not run")
	}
	res, err = r.Up(context.Background())
	if err != nil || len(res.Applied) != 0 {
		t.Fatalf("second run: %v, applied %v", err, res.Applied)
	}
	if n := recordedCount(t, dsn); n != numReal+1 {
		t.Fatalf("recorded %d", n)
	}
	if !lockFree(t, dsn) {
		t.Fatal("lock left held")
	}
}

// What production looks like today: built by the psql loop, no schema_migrations.
func TestBaselineAdoptsTheOldPsqlLoop(t *testing.T) {
	dsn := newDB(t)
	ctx := context.Background()
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	ms, _ := Load(withFiles(nil), legacyThrough)
	for _, m := range ms {
		if !m.Legacy() { // the psql loop only ever built 0001..0002
			continue
		}
		if _, err := c.Exec(ctx, m.SQL); err != nil {
			t.Fatalf("%s: %v", m.Version, err)
		}
	}
	c.Close(ctx)

	r := runner(dsn, withFiles(nil))
	if _, err := r.Up(ctx); !errors.Is(err, ErrNeedsBaseline) {
		t.Fatalf("up before baseline: %v", err)
	}
	if _, err := r.Baseline(ctx, 99); err == nil {
		t.Fatal("baseline past the last file must fail")
	}
	res, err := r.Baseline(ctx, legacyThrough)
	if err != nil || len(res.Applied) != legacyThrough {
		t.Fatalf("baseline: %v, %v", err, res.Applied)
	}
	// Baseline again is harmless.
	if res, err = r.Baseline(ctx, legacyThrough); err != nil || len(res.Applied) != 0 {
		t.Fatalf("second baseline: %v, %v", err, res.Applied)
	}
	// The files after the legacy ones apply normally, once.
	res, err = r.Up(ctx)
	if err != nil || len(res.Applied) != numReal-legacyThrough {
		t.Fatalf("up after baseline must apply only the later real files: %v, %v", err, res.Applied)
	}
	// And the next file applies normally.
	r2 := runner(dsn, withFiles(map[string]string{"9001_note.sql": add15}))
	res, err = r2.Up(ctx)
	if err != nil || len(res.Applied) != 1 || res.Applied[0] != "9001_note" {
		t.Fatalf("9001: %v, %v", err, res.Applied)
	}
	// A recorded checksum is the real file's.
	want := ms[0].Checksum
	if got := query1[string](t, dsn, `select checksum from schema_migrations where version='0001_base'`); got != want {
		t.Fatalf("checksum %s != %s", got, want)
	}
}

func TestBaselineRefusesAnEmptyDatabase(t *testing.T) {
	dsn := newDB(t)
	if _, err := runner(dsn, withFiles(nil)).Baseline(context.Background(), legacyThrough); err == nil {
		t.Fatal("want an error")
	}
}

func TestConcurrentRunnersSerialize(t *testing.T) {
	dsn := newDB(t)
	files := withFiles(map[string]string{"9001_note.sql": add15})
	ctx := context.Background()

	// One waits: A holds the lock for 700ms after taking it.
	locked := make(chan struct{})
	a := runner(dsn, files)
	a.afterLock = func() { close(locked); time.Sleep(700 * time.Millisecond) }
	b := runner(dsn, files)
	var ra, rb Result
	var ea, eb error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); ra, ea = a.Up(ctx) }()
	<-locked
	go func() { defer wg.Done(); rb, eb = b.Up(ctx) }()
	wg.Wait()
	if ea != nil || eb != nil {
		t.Fatalf("a=%v b=%v", ea, eb)
	}
	if len(ra.Applied) != numReal+1 || len(rb.Applied) != 0 {
		t.Fatalf("a applied %d, b applied %d", len(ra.Applied), len(rb.Applied))
	}
	if rb.Waited < 400*time.Millisecond {
		t.Fatalf("b did not wait: %s", rb.Waited)
	}
	if n := recordedCount(t, dsn); n != numReal+1 {
		t.Fatalf("recorded %d", n)
	}
	if !lockFree(t, dsn) {
		t.Fatal("lock left held")
	}
}

func TestManyConcurrentRunnersOnAFreshDatabase(t *testing.T) {
	dsn := newDB(t)
	files := withFiles(map[string]string{"9001_note.sql": add15})
	const n = 6
	var wg sync.WaitGroup
	results := make([]Result, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = runner(dsn, files).Up(context.Background())
		}(i)
	}
	wg.Wait()
	total := 0
	for i := range errs {
		if errs[i] != nil {
			t.Fatalf("runner %d: %v", i, errs[i])
		}
		total += len(results[i].Applied)
	}
	if total != numReal+1 { // every file applied exactly once across all runners
		t.Fatalf("applied %d files in total, want %d", total, numReal+1)
	}
	if recordedCount(t, dsn) != numReal+1 || !lockFree(t, dsn) {
		t.Fatal("inconsistent end state")
	}
}

func TestBusyWhenTheLockIsNeverReleased(t *testing.T) {
	dsn := newDB(t)
	ctx := context.Background()
	holder, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(ctx, `select pg_advisory_lock($1)`, lockKey); err != nil {
		t.Fatal(err)
	}
	r := runner(dsn, withFiles(nil))
	r.LockTimeout = 400 * time.Millisecond
	start := time.Now()
	_, err = r.Up(ctx)
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("want ErrBusy, got %v", err)
	}
	if d := time.Since(start); d < 300*time.Millisecond || d > 3*time.Second {
		t.Fatalf("waited %s", d)
	}
	holder.Close(ctx)
	if res, err := runner(dsn, withFiles(nil)).Up(ctx); err != nil || len(res.Applied) != numReal {
		t.Fatalf("after release: %v, %v", err, res.Applied)
	}
}

func TestChecksumMismatchIsRefused(t *testing.T) {
	dsn := newDB(t)
	ctx := context.Background()
	if _, err := runner(dsn, withFiles(map[string]string{"9001_note.sql": add15})).Up(ctx); err != nil {
		t.Fatal(err)
	}
	// someone edits the applied file and adds another
	edited := withFiles(map[string]string{
		"9001_note.sql":  add15 + "\n-- sneaky",
		"9002_other.sql": `alter table codes add column other text;`,
	})
	_, err := runner(dsn, edited).Up(ctx)
	if !errors.Is(err, ErrChecksum) {
		t.Fatalf("want ErrChecksum, got %v", err)
	}
	if recordedCount(t, dsn) != numReal+1 {
		t.Fatal("something was applied despite the mismatch")
	}
	if query1[bool](t, dsn, `select exists (select 1 from information_schema.columns where table_name='codes' and column_name='other')`) {
		t.Fatal("9002 ran")
	}
	if !lockFree(t, dsn) {
		t.Fatal("lock left held")
	}
	// baseline refuses the same
	if _, err := runner(dsn, edited).Baseline(ctx, 9001); !errors.Is(err, ErrChecksum) {
		t.Fatalf("baseline: %v", err)
	}
}

func TestFailingMigrationReleasesTheLockAndIsNotRecorded(t *testing.T) {
	dsn := newDB(t)
	ctx := context.Background()
	bad := withFiles(map[string]string{
		"9001_ok.sql":   add15,
		"9002_bad.sql":  "create table half (id int);\nselect 1/0;",
		"9003_next.sql": `alter table codes add column later text;`,
	})
	res, err := runner(dsn, bad).Up(ctx)
	if err == nil {
		t.Fatal("want an error")
	}
	if len(res.Applied) != numReal+1 { // every real file and 9001; 9002 failed, 9003 never ran
		t.Fatalf("applied %d: %v", len(res.Applied), res.Applied)
	}
	if recordedCount(t, dsn) != numReal+1 {
		t.Fatalf("recorded %d", recordedCount(t, dsn))
	}
	if query1[bool](t, dsn, `select to_regclass('public.half') is not null`) {
		t.Fatal("the failed file's table survived: not rolled back")
	}
	if !lockFree(t, dsn) {
		t.Fatal("lock still held after a failure")
	}
	// Fix the file: the next run picks up exactly where it stopped.
	fixed := withFiles(map[string]string{
		"9001_ok.sql":   add15,
		"9002_bad.sql":  "create table half (id int);",
		"9003_next.sql": `alter table codes add column later text;`,
	})
	res, err = runner(dsn, fixed).Up(ctx)
	if err != nil || len(res.Applied) != 2 {
		t.Fatalf("retry: %v, %v", err, res.Applied)
	}
}

// A file that has to wait behind a long transaction gives up (lock_timeout)
// instead of queueing and blocking every query behind it.
func TestFileLockTimeout(t *testing.T) {
	dsn := newDB(t)
	ctx := context.Background()
	if _, err := runner(dsn, withFiles(nil)).Up(ctx); err != nil {
		t.Fatal(err)
	}
	blocker, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close(ctx)
	if _, err := blocker.Exec(ctx, `begin; lock table codes in access exclusive mode`); err != nil {
		t.Fatal(err)
	}
	r := runner(dsn, withFiles(map[string]string{"9001_note.sql": add15}))
	r.FileLockTimeout = 300 * time.Millisecond
	if _, err := r.Up(ctx); err == nil {
		t.Fatal("want a lock timeout")
	}
	if recordedCount(t, dsn) != numReal || !lockFree(t, dsn) {
		t.Fatal("not clean after the timeout")
	}
}

func TestLintRunsBeforeTheDatabaseIsTouched(t *testing.T) {
	dsn := newDB(t)
	ctx := context.Background()
	_, err := runner(dsn, withFiles(map[string]string{"9001_drop.sql": `alter table codes drop column slug;`})).Up(ctx)
	if !errors.Is(err, ErrLint) {
		t.Fatalf("want ErrLint, got %v", err)
	}
	if query1[bool](t, dsn, `select to_regclass('public.schema_migrations') is not null or to_regclass('public.codes') is not null`) {
		t.Fatal("the database was touched")
	}
}

func TestContractAndNoTransactionFilesRun(t *testing.T) {
	dsn := newDB(t)
	ctx := context.Background()
	files := withFiles(map[string]string{
		"9001_note.sql":          add15,
		"9002_idx.sql":           "-- migrate: no-transaction\ncreate index concurrently if not exists codes_note_idx on codes (slug, note);",
		"9003_drop_contract.sql": "-- contract: requires >= 2.0.0\nalter table codes drop column note;",
	})
	res, err := runner(dsn, files).Up(ctx)
	if err != nil || len(res.Applied) != numReal+3 {
		t.Fatalf("%v, applied %d", err, len(res.Applied))
	}
	if query1[bool](t, dsn, `select exists (select 1 from information_schema.columns where table_name='codes' and column_name='note')`) {
		t.Fatal("contract did not run")
	}
}

func TestStatus(t *testing.T) {
	dsn := newDB(t)
	r := runner(dsn, withFiles(map[string]string{"9001_note.sql": add15}))
	lines, err := r.Status(context.Background())
	if err != nil || len(lines) != numReal+1 || lines[0] != "pending\t0001_base" {
		t.Fatalf("%v %v", err, lines)
	}
}
