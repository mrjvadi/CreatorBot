package tgfiles

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

func fake(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New("123:SECRET", srv.URL, nil)
}

func reply(w http.ResponseWriter, v any) {
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": v})
}

func TestSendDocumentUploadsTheBytes(t *testing.T) {
	var got struct{ chat, name, body string }
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/bot123:SECRET/sendDocument") {
			t.Errorf("path %s", r.URL.Path)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatal(err)
		}
		got.chat = r.FormValue("chat_id")
		f, hdr, err := r.FormFile("document")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(f)
		got.name, got.body = hdr.Filename, string(b)
		reply(w, map[string]any{"message_id": 9, "chat": map[string]any{"id": 5}})
	})
	m, err := c.SendDocument(context.Background(), 5, "b.json", []byte(`{"a":1}`), "cap")
	if err != nil || m.MessageID != 9 {
		t.Fatalf("%v %+v", err, m)
	}
	if got.chat != "5" || got.name != "b.json" || got.body != `{"a":1}` {
		t.Fatalf("%+v", got)
	}
}

func TestDownloadRefusesAnOversizeFileBeforeFetching(t *testing.T) {
	fetched := false
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/file/") {
			fetched = true
		}
		reply(w, map[string]any{"file_path": "docs/x.json", "file_size": 999})
	})
	if _, err := c.Download(context.Background(), "F", 10); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
	if fetched {
		t.Fatal("fetched a file it was told is too large")
	}
}

func TestDownloadReadsTheFile(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/file/bot123:SECRET/docs/x.json") {
			_, _ = w.Write([]byte("hello"))
			return
		}
		reply(w, map[string]any{"file_path": "docs/x.json", "file_size": 5})
	})
	b, err := c.Download(context.Background(), "F", 100)
	if err != nil || string(b) != "hello" {
		t.Fatalf("%v %q", err, b)
	}
	// A server that lies about the size is still bounded.
	c2 := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/file/") {
			_, _ = w.Write([]byte(strings.Repeat("x", 50)))
			return
		}
		reply(w, map[string]any{"file_path": "p", "file_size": 1})
	})
	if _, err := c2.Download(context.Background(), "F", 10); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func rightsServer(t *testing.T, chatType, status string, canPost *bool) *Client {
	return fake(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getChat"):
			reply(w, map[string]any{"id": -100, "type": chatType, "title": "S"})
		case strings.HasSuffix(r.URL.Path, "/getChatMember"):
			var p map[string]any
			_ = json.NewDecoder(r.Body).Decode(&p)
			if int64(p["user_id"].(float64)) != 123 {
				t.Errorf("asked about %v, not the bot", p["user_id"])
			}
			m := map[string]any{"status": status}
			if canPost != nil {
				m["can_post_messages"] = *canPost
			}
			reply(w, m)
		}
	})
}

func TestBotRights(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name, typ, status string
		post              *bool
		want              string
	}{
		{"channel admin who can post", "channel", "administrator", &yes, ReasonOK},
		{"channel admin without the post right", "channel", "administrator", &no, ReasonCannotPost},
		{"channel admin, right not sent", "channel", "administrator", nil, ReasonCannotPost},
		{"channel creator", "channel", "creator", nil, ReasonOK},
		{"plain member", "channel", "member", nil, ReasonNotAdmin},
		{"supergroup admin", "supergroup", "administrator", nil, ReasonOK},
		{"private chat", "private", "member", nil, ReasonPrivate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, err := rightsServer(t, tc.typ, tc.status, tc.post).BotRights(context.Background(), -100)
			if err != nil || r.Reason != tc.want {
				t.Fatalf("got %q err %v, want %q", r.Reason, err, tc.want)
			}
		})
	}
}

func TestAChatTheBotCannotSeeIsReportedNotFound(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": "Bad Request: chat not found"})
	})
	r, err := c.BotRights(context.Background(), -1)
	if err != nil || r.Reason != ReasonNotFound {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestATransportErrorNeverCarriesTheToken(t *testing.T) {
	c := New("123:SECRET", "http://127.0.0.1:1", nil)
	_, err := c.SendDocument(context.Background(), 1, "x", []byte("y"), "")
	if err == nil || strings.Contains(err.Error(), "SECRET") || !errors.Is(err, tg.ErrNetwork) {
		t.Fatalf("got %v", err)
	}
}

func TestSendPhotoUploadsTheBytesWithCaptionAndKeyboard(t *testing.T) {
	var field, caption, mode, markup, body string
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/bot123:SECRET/sendPhoto") {
			t.Errorf("path %s", r.URL.Path)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
			return
		}
		caption, mode, markup = r.FormValue("caption"), r.FormValue("parse_mode"), r.FormValue("reply_markup")
		for k, fh := range r.MultipartForm.File {
			field = k
			f, _ := fh[0].Open()
			b, _ := io.ReadAll(f)
			body = string(b)
		}
		reply(w, map[string]any{"message_id": 5})
	})
	kb := &tg.InlineKeyboardMarkup{InlineKeyboard: [][]tg.InlineKeyboardButton{{{Text: "x", CallbackData: "y"}}}}
	m, err := c.SendPhoto(context.Background(), 7, "qr.png", []byte("PNG"), "<b>hi</b>", kb)
	if err != nil || m.MessageID != 5 {
		t.Fatal(m, err)
	}
	if field != "photo" || body != "PNG" || caption != "<b>hi</b>" || mode != "HTML" || !strings.Contains(markup, `"callback_data":"y"`) {
		t.Fatalf("field=%q body=%q caption=%q mode=%q markup=%q", field, body, caption, mode, markup)
	}
}
