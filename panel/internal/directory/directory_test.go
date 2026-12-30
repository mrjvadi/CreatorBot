package directory

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "bots.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFileDirectory(t *testing.T) {
	p := write(t, `{"bots":[
	  {"instance":"a","product":"uploader","title":"A","admin_url":"http://10.0.0.1:8081","admins":[1,2]},
	  {"instance":"b","product":"uploader","title":"B","admin_url":"http://10.0.0.2:8081","admins":[2]}]}`)
	d, err := NewFile(p)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if bots, _ := d.BotsFor(ctx, 1); len(bots) != 1 || bots[0].Instance != "a" {
		t.Fatalf("user 1: %+v", bots)
	}
	if bots, _ := d.BotsFor(ctx, 2); len(bots) != 2 {
		t.Fatalf("user 2: %+v", bots)
	}
	if bots, _ := d.BotsFor(ctx, 3); len(bots) != 0 {
		t.Fatalf("user 3: %+v", bots)
	}
	if b, ok, _ := d.Bot(ctx, "b", 1); ok || b.Instance != "b" {
		t.Fatalf("b for 1: %+v %v", b, ok)
	}
	if _, ok, _ := d.Bot(ctx, "b", 2); !ok {
		t.Fatal("b for 2")
	}
	if _, ok, _ := d.Bot(ctx, "zzz", 2); ok {
		t.Fatal("unknown instance")
	}

	// Edits are picked up without a restart.
	if err := os.WriteFile(p, []byte(`{"bots":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if bots, _ := d.BotsFor(ctx, 2); len(bots) != 0 {
		t.Fatalf("after edit: %+v", bots)
	}
}

func TestFileDirectoryRefusesBadFiles(t *testing.T) {
	for name, body := range map[string]string{
		"not json":    `{`,
		"no instance": `{"bots":[{"admin_url":"http://x"}]}`,
		"bad url":     `{"bots":[{"instance":"a","admin_url":"10.0.0.1:8081"}]}`,
	} {
		if _, err := NewFile(write(t, body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := NewFile(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Error("missing file accepted")
	}
}
