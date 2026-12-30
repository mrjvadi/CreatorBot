package migrate

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"testing/fstest"
)

// lintLegacyThrough is where the fixtures draw the line between files the old
// psql loop applied and files the runner owns.
const lintLegacyThrough = 14

func mk(t *testing.T, name, sql string) Migration {
	t.Helper()
	ms, err := Load(fstest.MapFS{name: {Data: []byte(sql)}}, lintLegacyThrough)
	if err != nil {
		t.Fatal(err)
	}
	return ms[0]
}

func TestLint(t *testing.T) {
	cases := []struct {
		name, file, sql string
		want            string // substring of the first violation; "" = clean
	}{
		// allowed: expand
		{"add nullable column", "0015_a.sql", `alter table codes add column note text;`, ""},
		{"add column with default", "0015_a.sql", `alter table codes add column n int not null default 0;`, ""},
		{"add column if not exists", "0015_a.sql", `ALTER TABLE codes ADD COLUMN IF NOT EXISTS note text;`, ""},
		{"create table with rls", "0015_a.sql", `create table t (instance_id text not null, x int not null);
alter table t enable row level security; alter table t force row level security;
create policy t_tenant on t using (instance_id = product_current_instance());
grant select, insert on t to product_app;`, ""},
		{"not null column on a table created in the same file", "0015_a.sql", `create table t (id int); alter table t add column y int not null;`, ""},
		{"index", "0015_a.sql", `create index i on codes (slug);`, ""},
		{"drop index is harmless", "0015_a.sql", `drop index if exists i;`, ""},
		{"not valid constraint", "0015_a.sql", `alter table codes add constraint c check (n > 0) not valid;`, ""},
		{"validate constraint", "0016_a.sql", `alter table codes validate constraint c;`, ""},
		{"drop not null is an expand", "0015_a.sql", `alter table codes alter column note drop not null;`, ""},
		{"set default", "0015_a.sql", `alter table codes alter column n set default 1;`, ""},
		{"create or replace function with drop in a string", "0015_a.sql", `create or replace function f() returns text language sql as $$ select 'drop table x' $$;`, ""},
		{"keywords in comments and strings", "0015_a.sql", "-- drop table codes\n/* rename */ insert into settings values ('drop; rename');", ""},
		{"enum add value", "0015_a.sql", `alter type kind add value 'x';`, ""},

		// refused
		{"drop column", "0015_a.sql", `alter table codes drop column note;`, "drop"},
		{"drop table", "0015_a.sql", `drop table codes;`, "drop"},
		{"drop policy", "0015_a.sql", `drop policy codes_tenant on codes;`, "drop"},
		{"drop constraint", "0015_a.sql", `alter table codes drop constraint c;`, "drop"},
		{"rename column", "0015_a.sql", `alter table codes rename column title to name;`, "rename"},
		{"rename table", "0015_a.sql", `alter table codes rename to snippets;`, "rename"},
		{"alter type", "0015_a.sql", `alter table codes alter column n type bigint;`, "type"},
		{"alter type using", "0015_a.sql", `alter table codes alter column n set data type text using n::text;`, "type"},
		{"set not null", "0015_a.sql", `alter table codes alter column note set not null;`, "set not null"},
		{"add not null without default", "0015_a.sql", `alter table codes add column x int not null;`, "not null"},
		{"add check without not valid", "0015_a.sql", `alter table codes add constraint c check (n > 0);`, "NOT VALID"},
		{"add fk without not valid", "0015_a.sql", `alter table codes add foreign key (x) references folders (id);`, "NOT VALID"},
		{"truncate", "0015_a.sql", `truncate codes;`, "truncate"},
		{"drop hidden in a DO block", "0015_a.sql", `do $$ begin execute 'drop table codes'; end $$;`, "DO block"},
		{"one bad statement among good ones", "0015_a.sql", `alter table codes add column a text; alter table codes drop column b;`, "drop"},
		{"two actions, second drops", "0015_a.sql", `alter table codes add column a text, drop column b;`, "drop"},
		{"begin", "0015_a.sql", "begin;\nalter table codes add column a text;\ncommit;", "begin/commit"},
		{"concurrently without marker", "0015_a.sql", `create index concurrently i on codes (slug);`, "concurrently"},

		// contract
		{"contract file may drop, with header", "0016_x_contract.sql", "-- contract: requires >= 1.4.0\nalter table codes drop column note;", ""},
		{"contract file needs the header", "0016_x_contract.sql", `alter table codes drop column note;`, "contract: requires"},
		{"contract file still may not begin", "0016_x_contract.sql", "-- contract: requires >= 1.4.0\nbegin; drop table x; commit;", "begin/commit"},
		{"contract name does not excuse a plain drop", "0016_x.sql", "-- contract: requires >= 1.4.0\ndrop table codes;", "drop"},

		// no-transaction
		{"concurrently with marker", "0017_i.sql", "-- migrate: no-transaction\ncreate index concurrently if not exists i on codes (slug);", ""},
		{"no-transaction with two statements", "0017_i.sql", "-- migrate: no-transaction\ncreate index concurrently if not exists i on codes (slug); select 1;", "exactly one"},

		// legacy files are exempt
		{"legacy file keeps its begin/commit", "0014_x.sql", "begin; alter table users add column p boolean not null default false; drop table z; commit;", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			vs := Lint(mk(t, c.file, c.sql))
			if c.want == "" {
				if len(vs) != 0 {
					t.Fatalf("want clean, got %v", vs)
				}
				return
			}
			if len(vs) == 0 {
				t.Fatalf("want a violation containing %q, got none", c.want)
			}
			if got := vs[0].Rule + " " + vs[0].Stmt; !strings.Contains(strings.ToLower(got), strings.ToLower(c.want)) {
				t.Fatalf("want violation containing %q, got %v", c.want, vs)
			}
		})
	}
}

func TestLoadNaming(t *testing.T) {
	for name, files := range map[string]fstest.MapFS{
		"misnamed":  {"0015-bad.sql": {Data: []byte("select 1")}},
		"duplicate": {"0015_a.sql": {Data: []byte("select 1")}, "0015_b.sql": {Data: []byte("select 1")}},
	} {
		if _, err := Load(files, lintLegacyThrough); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

// An applied file is recorded with its checksum, and a changed checksum stops
// the run: so the algorithm and its input (the file's bytes, untouched) must
// never change. This is the sha256 of a file that was already applied.
func TestTheChecksumOfAnAppliedFileIsStable(t *testing.T) {
	ms, err := Load(fstest.MapFS{"0001_x.sql": {Data: []byte("create table t (id int);\n")}}, lintLegacyThrough)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("create table t (id int);\n"))
	if got := hex.EncodeToString(sum[:]); ms[0].Checksum != got {
		t.Fatalf("checksum %s is not the sha256 of the file bytes %s", ms[0].Checksum, got)
	}
}
