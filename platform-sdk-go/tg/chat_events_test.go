package tg

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAJoinRequestUpdateCarriesTheLinkItCameThrough(t *testing.T) {
	const raw = `{"update_id":9,"chat_join_request":{"chat":{"id":-100,"type":"channel"},"from":{"id":7},
		"user_chat_id":7,"date":5,"invite_link":{"invite_link":"https://t.me/+x","name":"ad1","creator":{"id":3},"creates_join_request":true}}}`
	var u Update
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		t.Fatal(err)
	}
	r := u.ChatJoinRequest
	if r == nil || r.From.ID != 7 || r.Chat.ID != -100 || r.InviteLink == nil ||
		r.InviteLink.Name != "ad1" || !r.InviteLink.CreatesJoinRequest || r.InviteLink.Creator.ID != 3 {
		t.Fatalf("decoded %+v", r)
	}
	if UpdateChatJoinRequest != "chat_join_request" {
		t.Fatal("update kind name")
	}
}

func TestAMemberUpdateCarriesWhoDidItTheLinkAndTheRights(t *testing.T) {
	const raw = `{"update_id":1,"my_chat_member":{"chat":{"id":-5},"from":{"id":11},"date":1,
		"old_chat_member":{"status":"member","user":{"id":2}},
		"new_chat_member":{"status":"administrator","user":{"id":2},"can_invite_users":true,
			"can_post_messages":true,"can_edit_messages":true,"can_delete_messages":true},
		"invite_link":{"invite_link":"l","name":"n","creator":{"id":1},"creates_join_request":true}}}`
	var u Update
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		t.Fatal(err)
	}
	m := u.MyChatMember
	n := m.NewChatMember
	if m.From.ID != 11 || !n.CanInviteUsers || !n.CanPostMessages || !n.CanEditMessages || !n.CanDeleteMessages {
		t.Fatalf("decoded %+v", m)
	}
	if m.InviteLink == nil || !m.InviteLink.CreatesJoinRequest {
		t.Fatalf("invite link %+v", m.InviteLink)
	}
}

func TestLeaveChatAsksTelegramToLeave(t *testing.T) {
	f, c, done := okFake(t, `true`)
	defer done()
	if err := c.LeaveChat(context.Background(), -100); err != nil {
		t.Fatal(err)
	}
	if f.calls[0] != "leaveChat" || f.last["chat_id"] != float64(-100) {
		t.Fatalf("%v %v", f.calls, f.last)
	}
}

func TestGetChatMemberCountReturnsTheNumber(t *testing.T) {
	f, c, done := okFake(t, `1234`)
	defer done()
	n, err := c.GetChatMemberCount(context.Background(), -100)
	if err != nil || n != 1234 {
		t.Fatalf("%d %v", n, err)
	}
	if f.calls[0] != "getChatMemberCount" {
		t.Fatal(f.calls)
	}
}

func TestEditMessageReplyMarkupSendsOnlyTheButtons(t *testing.T) {
	f, c, done := okFake(t, `true`)
	defer done()
	kb := &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{{{Text: "x", CallbackData: "d"}}}}
	if err := c.EditMessageReplyMarkup(context.Background(), 5, 6, kb); err != nil {
		t.Fatal(err)
	}
	if f.calls[0] != "editMessageReplyMarkup" || f.last["reply_markup"] == nil || f.last["text"] != nil || len(f.last) != 3 {
		t.Fatalf("%v %v", f.calls, f.last)
	}
	if err := c.EditMessageReplyMarkup(context.Background(), 5, 6, nil); err != nil {
		t.Fatal(err)
	}
	if _, has := f.last["reply_markup"]; has {
		t.Fatal("a nil keyboard must leave reply_markup out so Telegram removes the buttons")
	}
}

func TestPremiumIsDecodedAndRevokeSendsTheLink(t *testing.T) {
	var u User
	if err := json.Unmarshal([]byte(`{"id":1,"is_premium":true}`), &u); err != nil || !u.IsPremium {
		t.Fatalf("decoded %+v %v", u, err)
	}
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/revokeChatInviteLink") {
			t.Errorf("path %s", r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"ok":true,"result":{"invite_link":"https://t.me/+x"}}`))
	}))
	defer srv.Close()
	c, err := New("1:abc", WithBase(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	l, err := c.RevokeChatInviteLink(context.Background(), -100, "https://t.me/+x")
	if err != nil || l.InviteLink != "https://t.me/+x" || got["invite_link"] != "https://t.me/+x" || got["chat_id"] != float64(-100) {
		t.Fatalf("%+v %v %v", l, err, got)
	}
}

func TestApproveAndDeclineChatJoinRequestAskTelegram(t *testing.T) {
	f, c, done := okFake(t, `true`)
	defer done()
	if err := c.ApproveChatJoinRequest(context.Background(), -100, 42); err != nil {
		t.Fatal(err)
	}
	if f.calls[0] != "approveChatJoinRequest" || f.last["chat_id"] != float64(-100) || f.last["user_id"] != float64(42) {
		t.Fatalf("%v %v", f.calls, f.last)
	}
	if err := c.DeclineChatJoinRequest(context.Background(), -100, 43); err != nil {
		t.Fatal(err)
	}
	if f.calls[1] != "declineChatJoinRequest" || f.last["user_id"] != float64(43) {
		t.Fatalf("%v %v", f.calls, f.last)
	}
}
