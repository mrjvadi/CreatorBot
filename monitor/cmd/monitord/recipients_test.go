package main

import (
	"context"
	"strings"
	"testing"

	"github.com/mrjvadi/monitor/internal/testdb"
)

func TestRecipientsCommandSetsAndListsBothLists(t *testing.T) {
	db := testdb.New(t)
	t.Setenv("MONITOR_DSN", db.AppDSN)
	t.Setenv("SERVICE_HMAC_SECRET", "test-only-secret")
	run := func(args ...string) (string, error) {
		var out strings.Builder
		err := recipients(context.Background(), args, &out)
		return out.String(), err
	}
	for _, step := range []struct {
		args []string
		want string
	}{
		{nil, "group: none\nallow: none\n"},
		{[]string{"group", "-1001"}, "group: -1001\nallow: none\n"},
		{[]string{"allow", "7", "8"}, "group: -1001\nallow: 7 8\n"},
		{[]string{"allow", "none"}, "group: -1001\nallow: none\n"},
		{nil, "group: -1001\nallow: none\n"},
	} {
		got, err := run(step.args...)
		if err != nil || got != step.want {
			t.Fatalf("%v: %q, %v; want %q", step.args, got, err, step.want)
		}
	}
	for _, bad := range [][]string{{"group"}, {"owner", "1"}, {"allow", "x"}, {"allow", "0"}} {
		if _, err := run(bad...); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if got, _ := run(); got != "group: -1001\nallow: none\n" {
		t.Errorf("a refused change altered the lists: %q", got)
	}
}
