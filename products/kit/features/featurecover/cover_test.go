package featurecover_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mrjvadi/products/kit/features"
	"github.com/mrjvadi/products/kit/features/featurecover"
)

const bot = `package bot
const cbHome = "h"
func f() {
	switch cmd {
	case "start":
	}
	if cmd == "help" {
	}
	switch updateloop.Command(text) {
	case "panel":
	}
	switch kind {
	case "ck":
	}
	_ = "rb:" + code
	go b.Sync(ctx)
	p.Loops.Go(func() { stat.Run(ctx) })
	run.EveryAfter(ctx, d, reg.Sweep)
	p.Start("link server", srv.Serve)
	r.Handle(linkv1.OpMemberCheck, h)
	m.HandleFunc("GET /api/x", h)
}
`

func TestEveryKindOfSurfaceIsFoundAndAnUnlistedOneFails(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bot.go"), []byte(bot), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "route.tsx"), []byte("export const routes = [{ path: '/x' }]"), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := featurecover.Scan(featurecover.Source{Bot: []string{dir}, Web: dir})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"callback:ck", "callback:h", "callback:rb", "command:help", "command:panel", "command:start", "job:b.Sync", "job:reg.Sweep", "job:srv.Serve",
		"job:stat.Run", "op:OpMemberCheck", "page:/x", "route:GET /api/x"}
	if !slices.Equal(found, want) {
		t.Fatal(found)
	}
	c := features.Catalogue{{Key: "a", Group: "g", Fa: "f", HelpFa: "h"}}
	got := featurecover.Problems(c, found, featurecover.Map{Features: map[string][]string{"a": found[1:], "b": {"command:gone"}},
		Exempt: map[string][]string{"": nil}})
	text := strings.Join(got, "\n")
	for _, part := range []string{"no switch and no exemption: callback:ck", "not a feature: b", "listed but not in the code: command:gone", "needs its reason"} {
		if !strings.Contains(text, part) {
			t.Error("missing", part, got)
		}
	}
}
