package tools

import (
	"context"
	"slices"
	"testing"
)

func TestOnlyTheToolsAMessageCanNeedGoWithIt(t *testing.T) {
	// The asker of these tests has sent a file, so reading it is always there.
	ask := func(question string) *Session { return priced(&fakePrices{}, question) }
	if got := offered(ask("سلام")); !slices.Equal(got, []string{"read_file", "more_tools"}) {
		t.Error("a greeting:", got)
	}
	if got := offered(ask("پایتخت ژاپن کجاست و چرا")); !slices.Equal(got, []string{"read_file", "web_search", "more_tools"}) {
		t.Error("a question:", got)
	}
	s := ask("سلام")
	s.Call(context.Background(), "more_tools", "")
	if got := offered(s); len(got) < 5 || slices.Contains(got, "more_tools") || len(s.Used()) != 0 {
		t.Error("asked for more:", got, s.Used())
	}
}
