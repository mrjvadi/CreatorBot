package rollout_test

import (
	"context"
	"testing"
	"time"

	"github.com/mrjvadi/creator/internal/notify"
)

// The order of releases is by label (0032), with 1.0.0 … 1.2.0 already there:
// 1.4.0 is built first, the fix 1.3.2 after it.

func orderEnv(t *testing.T) *env {
	t.Helper()
	e := fixEnv(t)
	e.publish("ver_14", "1.4.0", false, true)
	e.publish("ver_132", "1.3.2", false, true)
	return e
}

func TestTheNewestReleaseIsTheHighestNumberNotTheLastBuilt(t *testing.T) {
	ctx := context.Background()
	e := orderEnv(t)
	e.add("inst:a", "ver_14", "srv_a")

	got, err := e.s.NewestVersion(ctx, "prod_up")
	if err != nil || got.ID != "ver_14" {
		t.Fatalf("a new bot would run %s %v", got.ID, err)
	}
	va := e.versions("inst:a")
	if va.Versions[0].ID != "ver_14" || !va.Versions[0].IsLatest {
		t.Fatalf("choice list: %+v", va.Versions[0])
	}
	if o := option(t, va, "ver_132"); o.IsLatest || !o.Downgrade {
		t.Fatalf("1.3.2 offered to a bot on 1.4.0 as %+v", o)
	}
	lists, err := e.s.Versions(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range lists[0].Versions {
		if v.Latest != (v.ID == "ver_14") {
			t.Fatalf("latest badge on %s: %v", v.Version, v.Latest)
		}
	}
	catalog, err := e.s.AdminCatalog(ctx)
	if err != nil || catalog[0].Versions[0].ID != "ver_14" {
		t.Fatalf("admin catalog: %+v %v", catalog, err)
	}
}

func TestOnlyABotBelowIsToldAboutANewVersion(t *testing.T) {
	e := orderEnv(t)
	e.add("inst:a", "ver_14", "srv_a")
	e.add("inst:b", "ver_132", "srv_a")
	due, err := (notify.VersionPG{Pool: e.pool}).Due(context.Background(), e.clk.Now(), 24*time.Hour, 50, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, c := range due {
		got[c.Instance+" "+c.VersionID] = true
	}
	if !got["inst:b ver_14"] || got["inst:a ver_132"] {
		t.Fatalf("notices: %v", got)
	}
}

func TestTheSchemaFloorNeedsBothTheNumberAndTheBuildOrder(t *testing.T) {
	e := orderEnv(t)
	e.publish("ver_15", "1.5.0", false, true)
	e.publish("ver_141", "1.4.1", false, true)
	// 1.5.0's migration declared that code older than 1.4.0 cannot read it.
	e.exec(`update product_versions set rollback_floor_version_id = 'ver_14' where id = 'ver_15'`)
	for target, want := range map[string]string{
		"ver_132": "true",  // built after 1.4.0, but a lower number
		"ver_3":   "true",  // older both ways
		"ver_14":  "false", // the floor itself
		"ver_141": "false",
	} {
		if got := e.scalar(`select schema_blocked($1, null)::text`, target); got != "false" {
			t.Fatalf("%s blocked before any migration: %s", target, got)
		}
		e.exec(`insert into version_migrations (version_id, server_id, key, state, finished_at)
		        values ('ver_15', 'srv_a', 'mig:ver_15:a:1', 'succeeded', now()) on conflict do nothing`)
		if got := e.scalar(`select schema_blocked($1, 'srv_a')::text`, target); got != want {
			t.Fatalf("%s blocked = %s", target, got)
		}
		e.exec(`delete from version_migrations where version_id = 'ver_15'`)
	}
	// A higher number built before the floor release does not know its schema.
	e.exec(`update product_versions set rollback_floor_version_id = 'ver_141' where id = 'ver_15'`)
	e.exec(`insert into version_migrations (version_id, server_id, key, state, finished_at)
	        values ('ver_15', 'srv_a', 'mig:ver_15:a:2', 'succeeded', now())`)
	if got := e.scalar(`select schema_blocked('ver_15', 'srv_a')::text`); got != "true" {
		t.Fatal("1.5.0 was built before its floor 1.4.1 and is allowed")
	}
}

func TestLabelsWithoutNumbersKeepTheirPlaceInTime(t *testing.T) {
	e := orderEnv(t)
	e.publish("ver_nightly", "nightly", false, true)
	e.publish("ver_rc", "1.5.0-rc1", false, true)
	e.publish("ver_15", "1.5.0", false, true)
	got := e.scalar(`select string_agg(version, ' ' order by release_key(id), id) from product_versions where product_id = 'prod_up'`)
	if got != "1.0.0 1.1.0 1.2.0 1.3.2 1.4.0 nightly 1.5.0-rc1 1.5.0" {
		t.Fatal(got)
	}
}
