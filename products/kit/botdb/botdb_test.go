package botdb

import "testing"

var (
	platformEP = Endpoint{Domain: Platform, DSN: "postgres://svc@postgres-platform:5432/platform"}
	gbEP       = Endpoint{Domain: Bots, Region: "gb-london-1", DSN: "postgres://prov@pg-bots-gb-pooler:6432/postgres"}
	seEP       = Endpoint{Domain: Bots, Region: "se-stockholm-1", DSN: "postgres://prov@pg-bots-se-pooler:6432/postgres"}
	gbBot      = Instance{ID: "inst-1", Region: "gb-london-1"}
)

func TestCheckPair(t *testing.T) {
	if err := CheckPair(platformEP, gbEP); err != nil {
		t.Fatal(err)
	}
	same := Endpoint{Domain: Bots, Region: "gb-london-1", DSN: "postgres://x@postgres-platform:5432/bots"}
	if err := CheckPair(platformEP, same); err == nil {
		t.Fatal("shared host accepted")
	}
}

func TestProvisionRegionPinning(t *testing.T) {
	sql, err := ProvisionSQL(gbEP, gbBot, "SCRAM-SHA-256$4096:c2FsdA==$a2V5:a2V5")
	if err != nil || len(sql) != 5 {
		t.Fatalf("%v %v", sql, err)
	}
	if _, err := ProvisionSQL(seEP, gbBot, "SCRAM-SHA-256$4096:c2FsdA==$a2V5:a2V5"); err == nil {
		t.Fatal("cross-region provisioning accepted")
	}
	if _, err := ProvisionSQL(platformEP, gbBot, "SCRAM-SHA-256$4096:c2FsdA==$a2V5:a2V5"); err == nil {
		t.Fatal("provisioning in platform postgres accepted")
	}
}

func TestGuardAndBackupScope(t *testing.T) {
	if err := GuardQuery(gbEP, gbBot); err != nil {
		t.Fatal(err)
	}
	if err := GuardQuery(seEP, gbBot); err == nil {
		t.Fatal("cross-region query accepted")
	}
	if err := GuardQuery(platformEP, gbBot); err == nil {
		t.Fatal("bot querying platform postgres accepted")
	}
	b := BackupScope{Domain: Bots, Region: "gb-london-1", InstanceID: "inst-1"}
	if err := b.CheckRestore(gbEP, gbBot); err != nil {
		t.Fatal(err)
	}
	if err := b.CheckRestore(seEP, Instance{ID: "inst-1", Region: "se-stockholm-1"}); err == nil {
		t.Fatal("cross-region restore accepted")
	}
	p := BackupScope{Domain: Platform}
	if err := p.CheckRestore(gbEP, gbBot); err == nil {
		t.Fatal("platform backup into bots postgres accepted")
	}
}

func TestDragonflyKey(t *testing.T) {
	k, err := DragonflyKey(gbBot, "quota")
	if err != nil || k != "{gb-london-1:inst-1}:quota" {
		t.Fatalf("%q %v", k, err)
	}
}

func TestShardRegistryAndFailover(t *testing.T) {
	shards := []Shard{
		{ID: "gb-pg-1", Region: "gb-london-1", Kind: "postgres", Endpoint: "pg-bots-gb-pooler:6432", Capacity: 100, Used: 100, State: "accepting", ReplicaOK: true},
		{ID: "gb-pg-2", Region: "gb-london-1", Kind: "postgres", Endpoint: "pg-bots-gb2-pooler:6432", Capacity: 100, Used: 40, State: "accepting", ReplicaOK: true},
		{ID: "se-pg-1", Region: "se-stockholm-1", Kind: "postgres", Endpoint: "pg-bots-se-pooler:6432", Capacity: 100, Used: 0, State: "accepting", ReplicaOK: true},
	}
	got, err := PickShard(shards, gbBot, "postgres")
	if err != nil || got.ID != "gb-pg-2" {
		t.Fatalf("%+v %v", got, err)
	}
	plan, err := PlanFailover(got, gbBot)
	if err != nil || !plan.PromoteReplica || plan.RestartRegion != "gb-london-1" {
		t.Fatalf("%+v %v", plan, err)
	}
	if _, err := PlanFailover(shards[2], gbBot); err == nil {
		t.Fatal("cross-region failover accepted")
	}
}
