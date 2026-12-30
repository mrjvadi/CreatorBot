package deliver_test

import (
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/creator"
	"github.com/mrjvadi/monitor/internal/deliver"
	"github.com/mrjvadi/monitor/internal/lang"
)

func TestABotAlertNamesTheBotItsOwnerAndTheReason(t *testing.T) {
	bundle, err := lang.New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	p := bundle.Printer("en")
	now := time.Now()
	a := monitorv1.Alert{Kind: "failed", OpenedAt: now, Args: map[string]string{
		"name": "inst:p1", "product": "uploader", "reason": "exit_code_1",
	}}
	names := map[string]creator.Named{"inst:p1": {Username: "shop_bot", Owner: "77"}}

	got := deliver.Render(p, deliver.Name(a, names), now)
	for _, want := range []string{"<b>@shop_bot</b>", "Owner: <code>77</code>", "Id: <code>inst:p1</code>", "error code 1 (<code>exit_code_1</code>)"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if a.Args["name"] != "inst:p1" {
		t.Error("the stored alert was changed")
	}
	unknown := deliver.Render(p, deliver.Name(a, nil), now)
	if strings.Count(unknown, "inst:p1") != 1 {
		t.Errorf("an unknown bot is shown by its id, once: %q", unknown)
	}
	a.Args["reason"] = "crash_loop"
	if got := deliver.Render(p, a, now); !strings.Contains(got, "it keeps closing (<code>crash_loop</code>)") {
		t.Errorf("reason: %q", got)
	}
	service := monitorv1.Alert{Kind: "restart", Args: map[string]string{"name": "walletd", "count": "3"}}
	if got := deliver.Render(p, deliver.Name(service, names), now); !strings.Contains(got, "<b>walletd</b>") || strings.Contains(got, "Owner") {
		t.Errorf("a service: %q", got)
	}
}
