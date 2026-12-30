package tg

import (
	"context"
	"testing"
)

func TestEditWithOptionsTurnsThePreviewOff(t *testing.T) {
	f := &fakeAPI{t: t, handler: func(string, map[string]any) (int, string) { return 200, `{"ok":true,"result":true}` }}
	srv, c := f.serve()
	defer srv.Close()
	if err := c.EditMessageOpts(context.Background(), 5, 9, "<b>a</b>", SendOpts{ParseMode: "HTML", NoLinkPreview: true}); err != nil {
		t.Fatal(err)
	}
	want := `{"chat_id":5,"link_preview_options":{"is_disabled":true},"message_id":9,"parse_mode":"HTML","text":"<b>a</b>"}`
	if got := normal(t, f.last); got != normal(t, decode(t, want)) {
		t.Fatal(got)
	}
}
