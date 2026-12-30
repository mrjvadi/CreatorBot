package tg

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const token = "7654321:AAH-super-secret-token"

// fakeAPI is a Bot API that answers whatever it is told to.
type fakeAPI struct {
	t       *testing.T
	handler func(method string, params map[string]any) (status int, body string)
	calls   []string
	last    map[string]any
}

func (f *fakeAPI) serve() (*httptest.Server, *Client) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The path is /bot<token>/<method>. The token is never echoed back.
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/bot"), "/")
		if len(parts) != 2 || parts[0] != token {
			w.WriteHeader(401)
			w.Write([]byte(`{"ok":false,"error_code":401,"description":"Unauthorized"}`))
			return
		}
		method := parts[1]
		var params map[string]any
		_ = json.NewDecoder(r.Body).Decode(&params)
		f.calls = append(f.calls, method)
		f.last = params
		status, body := f.handler(method, params)
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	c, err := New(token, WithBase(srv.URL))
	if err != nil {
		f.t.Fatal(err)
	}
	return srv, c
}

func ok(result string) (int, string) { return 200, `{"ok":true,"result":` + result + `}` }

func TestATokenMustLookLikeOne(t *testing.T) {
	for _, bad := range []string{"", "   ", "no-colon"} {
		if _, err := New(bad); err == nil {
			t.Errorf("token %q must be refused", bad)
		}
	}
}

func TestTheTokenNeverAppearsInAnError(t *testing.T) {
	// This is the reason the package exists. Go's transport errors carry the
	// URL, and the URL carries the token, and an error is the most-copied
	// string in any incident.
	c, err := New(token, WithBase("http://127.0.0.1:1")) // nothing listens
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_, err = c.GetMe(ctx)
	if err == nil {
		t.Fatal("expected a failure")
	}
	msg := err.Error()
	if strings.Contains(msg, "super-secret") || strings.Contains(msg, "7654321") {
		t.Fatalf("the token leaked: %q", msg)
	}
	if !strings.Contains(msg, "getMe") {
		t.Fatalf("the error should name the method: %q", msg)
	}
	if !errors.Is(err, ErrNetwork) && !errors.Is(err, ErrTimeout) {
		t.Fatalf("a transport failure is classified, not passed through: %v", err)
	}
}

func TestAnAPIRefusalCarriesCodeAndDescription(t *testing.T) {
	f := &fakeAPI{t: t, handler: func(method string, _ map[string]any) (int, string) {
		return 400, `{"ok":false,"error_code":400,"description":"Bad Request: wrong file identifier/HTTP URL specified"}`
	}}
	srv, c := f.serve()
	defer srv.Close()

	_, err := c.SendFile(context.Background(), 1, "document", "stale", "")
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected an APIError, got %v", err)
	}
	if apiErr.Code != 400 || !apiErr.IsBadFileID() {
		t.Fatalf("got %+v", apiErr)
	}
	if strings.Contains(err.Error(), token) {
		t.Fatal("the token leaked")
	}
}

func TestA429SaysHowLongToWait(t *testing.T) {
	f := &fakeAPI{t: t, handler: func(string, map[string]any) (int, string) {
		return 429, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 7","parameters":{"retry_after":7}}`
	}}
	srv, c := f.serve()
	defer srv.Close()

	_, err := c.SendMessage(context.Background(), 1, "hi", nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !apiErr.IsTooManyRequests() {
		t.Fatalf("got %v", err)
	}
	if apiErr.RetryAfter != 7*time.Second {
		t.Fatalf("retry after = %v", apiErr.RetryAfter)
	}
}

func TestABlockedUserIsRecognised(t *testing.T) {
	e := &APIError{Code: 403, Description: "Forbidden: bot was blocked by the user"}
	if !e.IsBlocked() {
		t.Fatal("403 is blocked")
	}
	e = &APIError{Code: 400, Description: "Bad Request: chat not found"}
	if !e.IsBlocked() {
		t.Fatal("a chat that does not exist is as good as blocked")
	}
}

func TestGetUpdatesAcknowledgesWithTheOffset(t *testing.T) {
	// A bot that forgets the offset receives the same updates forever.
	f := &fakeAPI{t: t, handler: func(method string, _ map[string]any) (int, string) {
		return ok(`[{"update_id":100,"message":{"message_id":1,"chat":{"id":5,"type":"private"},"text":"hi"}}]`)
	}}
	srv, c := f.serve()
	defer srv.Close()

	ups, err := c.GetUpdates(context.Background(), 42, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(ups) != 1 || ups[0].UpdateID != 100 || ups[0].Message.Text != "hi" {
		t.Fatalf("got %+v", ups)
	}
	if f.last["offset"] != float64(42) || f.last["timeout"] != float64(30) {
		t.Fatalf("request carried %+v", f.last)
	}
}

func TestSendFilePicksTheMethodForTheKind(t *testing.T) {
	f := &fakeAPI{t: t, handler: func(string, map[string]any) (int, string) {
		return ok(`{"message_id":9,"chat":{"id":5,"type":"private"}}`)
	}}
	srv, c := f.serve()
	defer srv.Close()

	for kind, want := range map[string]string{
		"document": "sendDocument", "photo": "sendPhoto", "video": "sendVideo",
		"audio": "sendAudio", "voice": "sendVoice", "animation": "sendAnimation",
		"video_note": "sendVideoNote", "sticker": "sendSticker",
	} {
		f.calls = nil
		m, err := c.SendFile(context.Background(), 5, kind, "fid", "cap")
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if m.MessageID != 9 || f.calls[0] != want {
			t.Errorf("%s: called %v, message %d", kind, f.calls, m.MessageID)
		}
		if _, hasCaption := f.last["caption"]; hasCaption && (kind == "sticker" || kind == "video_note") {
			t.Errorf("%s cannot carry a caption", kind)
		}
	}
	if _, err := c.SendFile(context.Background(), 5, "hologram", "fid", ""); err == nil {
		t.Fatal("an unknown kind must be refused before the network")
	}
}

func TestAMediaGroupHasTelegramsSizeLimits(t *testing.T) {
	c, _ := New(token)
	if _, err := c.SendMediaGroup(context.Background(), 1, []InputMedia{{Type: "photo", Media: "a"}}); err == nil {
		t.Error("one item is not a group")
	}
	eleven := make([]InputMedia, 11)
	if _, err := c.SendMediaGroup(context.Background(), 1, eleven); err == nil {
		t.Error("eleven is more than Telegram takes")
	}
}

func TestExtractFindsTheMediaAndTheLargestPhoto(t *testing.T) {
	m := &Message{Photo: []FileRef{{FileID: "small"}, {FileID: "large"}}}
	kind, ref, found := Extract(m)
	if !found || kind != "photo" || ref.FileID != "large" {
		t.Fatalf("got %s %+v %v", kind, ref, found)
	}
	if _, _, found := Extract(&Message{Text: "just text"}); found {
		t.Fatal("text carries no media")
	}
	m = &Message{Document: &FileRef{FileID: "d", FileUniqueID: "du"}}
	if kind, ref, _ := Extract(m); kind != "document" || ref.FileUniqueID != "du" {
		t.Fatalf("got %s %+v", kind, ref)
	}
}

func TestAResponseThatIsNotJSONIsAnErrorNamingTheMethod(t *testing.T) {
	f := &fakeAPI{t: t, handler: func(string, map[string]any) (int, string) {
		return 502, `<html>Bad Gateway</html>`
	}}
	srv, c := f.serve()
	defer srv.Close()
	_, err := c.GetMe(context.Background())
	if err == nil || !strings.Contains(err.Error(), "getMe") || !strings.Contains(err.Error(), "502") {
		t.Fatalf("got %v", err)
	}
}

func TestGetUpdatesForAsksForExactlyTheKindsGiven(t *testing.T) {
	// chat_member is never sent unless named; the member-bot depends on it.
	f := &fakeAPI{t: t, handler: func(string, map[string]any) (int, string) { return ok(`[]`) }}
	srv, c := f.serve()
	defer srv.Close()

	if _, err := c.GetUpdatesFor(context.Background(), 7, 10*time.Second, []string{"my_chat_member", "chat_member"}); err != nil {
		t.Fatal(err)
	}
	got, _ := f.last["allowed_updates"].([]any)
	if len(got) != 2 || got[0] != "my_chat_member" || got[1] != "chat_member" || f.last["offset"] != float64(7) {
		t.Fatalf("request carried %+v", f.last)
	}
}

func TestGetUpdatesKeepsItsOriginalKinds(t *testing.T) {
	f := &fakeAPI{t: t, handler: func(string, map[string]any) (int, string) { return ok(`[]`) }}
	srv, c := f.serve()
	defer srv.Close()

	if _, err := c.GetUpdates(context.Background(), 1, time.Second); err != nil {
		t.Fatal(err)
	}
	got, _ := f.last["allowed_updates"].([]any)
	if len(got) != 3 || got[0] != "message" || got[1] != "callback_query" || got[2] != "inline_query" {
		t.Fatalf("existing callers must see no change: %+v", f.last["allowed_updates"])
	}
}

func TestAChatMemberUpdateDecodesBothStandings(t *testing.T) {
	f := &fakeAPI{t: t, handler: func(string, map[string]any) (int, string) {
		return ok(`[{"update_id":5,"chat_member":{"chat":{"id":-100,"type":"channel"},"from":{"id":9},"date":1700000000,
			"old_chat_member":{"status":"restricted","user":{"id":42},"is_member":false},
			"new_chat_member":{"status":"member","user":{"id":42}},
			"invite_link":{"invite_link":"https://t.me/+x","name":"ad","creator":{"id":1}},"via_join_request":true}},
			{"update_id":6,"my_chat_member":{"chat":{"id":-100,"type":"channel"},"from":{"id":9},"date":1700000001,
			"old_chat_member":{"status":"member","user":{"id":1}},
			"new_chat_member":{"status":"administrator","user":{"id":1},"can_invite_users":true}}}]`)
	}}
	srv, c := f.serve()
	defer srv.Close()

	ups, err := c.GetUpdates(context.Background(), 0, time.Second)
	if err != nil || len(ups) != 2 {
		t.Fatal(ups, err)
	}
	cm := ups[0].ChatMember
	if cm == nil || cm.Chat.ID != -100 || cm.Date != 1700000000 || cm.NewChatMember.Status != "member" || cm.NewChatMember.User.ID != 42 {
		t.Fatalf("chat_member: %+v", cm)
	}
	if cm.OldChatMember.IsMember == nil || *cm.OldChatMember.IsMember {
		t.Fatalf("is_member=false must decode as a present false: %+v", cm.OldChatMember)
	}
	if cm.NewChatMember.IsMember != nil {
		t.Fatal("an absent is_member must stay nil")
	}
	if cm.InviteLink == nil || cm.InviteLink.InviteLink != "https://t.me/+x" || cm.InviteLink.Name != "ad" || cm.InviteLink.Creator.ID != 1 || !cm.ViaJoinRequest {
		t.Fatalf("invite link: %+v", cm.InviteLink)
	}
	my := ups[1].MyChatMember
	if my == nil || my.NewChatMember.Status != "administrator" || !my.NewChatMember.CanInviteUsers || ups[1].ChatMember != nil {
		t.Fatalf("my_chat_member: %+v", my)
	}
}

func TestFileRefReadsTheOptionalFileSize(t *testing.T) {
	var m Message
	if err := json.Unmarshal([]byte(`{"message_id":1,"chat":{"id":1},"document":{"file_id":"a","file_unique_id":"b","file_size":1234},"video":{"file_id":"c","file_unique_id":"d"}}`), &m); err != nil {
		t.Fatal(err)
	}
	if m.Document.FileSize != 1234 {
		t.Fatalf("document size = %d", m.Document.FileSize)
	}
	if m.Video.FileSize != 0 {
		t.Fatalf("a missing size must read as 0 (unknown), got %d", m.Video.FileSize)
	}
}
