package tg

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDraftPhotoAndPreviewParameters(t *testing.T) {
	got := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if method == "sendPhoto" {
			f, _, err := r.FormFile("photo")
			if err != nil {
				t.Errorf("no photo part: %v", err)
				return
			}
			b, _ := io.ReadAll(f)
			got[method] = r.FormValue("chat_id") + "|" + r.FormValue("caption") + "|" + string(b)
		} else {
			b, _ := io.ReadAll(r.Body)
			got[method] = string(b)
		}
		result := `true`
		if method != "sendMessageDraft" && method != "sendChatAction" {
			result = `{"message_id":7}`
		}
		_, _ = io.WriteString(w, `{"ok":true,"result":`+result+`}`)
	}))
	defer srv.Close()
	c, err := New("1:secret", WithBase(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.SendMessageDraft(ctx, 5, 9, "working", true); err != nil {
		t.Fatal(err)
	}
	if err := c.SendChatAction(ctx, 5, "typing"); err != nil {
		t.Fatal(err)
	}
	m, err := c.SendPhotoBytes(ctx, 5_000_000_000, "a.jpg", []byte("JPG"), "<b>x</b>")
	if err != nil || m.MessageID != 7 {
		t.Fatal(m, err)
	}
	if _, err := c.SendMessageOpts(ctx, 5, "hi", SendOpts{NoLinkPreview: true}); err != nil {
		t.Fatal(err)
	}
	for method, want := range map[string]string{
		"sendMessageDraft": `"can_stop":true`,
		"sendChatAction":   `"action":"typing"`,
		"sendPhoto":        "5000000000|<b>x</b>|JPG",
		"sendMessage":      `"link_preview_options":{"is_disabled":true}`,
	} {
		if !strings.Contains(got[method], want) {
			t.Errorf("%s = %q, want %q", method, got[method], want)
		}
	}
}
