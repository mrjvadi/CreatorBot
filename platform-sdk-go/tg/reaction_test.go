package tg

import (
	"context"
	"testing"
)

func TestSetMessageReaction(t *testing.T) {
	f := &fakeAPI{t: t, handler: func(string, map[string]any) (int, string) { return 200, `{"ok":true,"result":true}` }}
	srv, c := f.serve()
	defer srv.Close()
	if err := c.SetMessageReaction(context.Background(), 5, 9, "❤"); err != nil {
		t.Fatal(err)
	}
	want := `{"chat_id":5,"message_id":9,"reaction":[{"type":"emoji","emoji":"❤"}]}`
	if got := normal(t, f.last); got != normal(t, decode(t, want)) {
		t.Fatal(got)
	}
}
