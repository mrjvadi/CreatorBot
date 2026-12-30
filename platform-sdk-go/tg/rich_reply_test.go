package tg

import (
	"context"
	"testing"
)

func TestRichReplyParameters(t *testing.T) {
	f := &fakeAPI{t: t, handler: func(string, map[string]any) (int, string) {
		return 200, `{"ok":true,"result":{"message_id":8}}`
	}}
	srv, c := f.serve()
	defer srv.Close()
	m, err := c.SendRichReply(context.Background(), 5, 9, "<p>a</p>", false, nil)
	if err != nil || m.MessageID != 8 {
		t.Fatal(m, err)
	}
	want := `{"chat_id":5,"reply_parameters":{"message_id":9},"rich_message":{"html":"<p>a</p>","is_rtl":false}}`
	if got := normal(t, f.last); got != normal(t, decode(t, want)) {
		t.Fatal(got)
	}
}
