package tg

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func okFake(t *testing.T, result string) (*fakeAPI, *Client, func()) {
	f := &fakeAPI{t: t, handler: func(string, map[string]any) (int, string) { return ok(result) }}
	srv, c := f.serve()
	return f, c, srv.Close
}

func TestSendFileKeepsItsPlainRequest(t *testing.T) {
	f, c, done := okFake(t, `{"message_id":1,"chat":{"id":5}}`)
	defer done()
	if _, err := c.SendFile(context.Background(), 5, "document", "FID", "cap"); err != nil {
		t.Fatal(err)
	}
	if len(f.last) != 3 || f.last["caption"] != "cap" || f.last["document"] != "FID" {
		t.Fatalf("plain SendFile must send chat_id, file, caption only: %+v", f.last)
	}
}

func TestSendFileOptsCarriesTheOptions(t *testing.T) {
	f, c, done := okFake(t, `{"message_id":1,"chat":{"id":5}}`)
	defer done()
	kb := &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{{{Text: "x", URL: "https://t.me/x"}}}}
	_, err := c.SendFileOpts(context.Background(), 5, "video", "FID", "cap", SendOpts{
		CaptionEntities: []MessageEntity{{Type: "bold", Offset: 0, Length: 3}}, ParseMode: "HTML",
		ProtectContent: true, ShowCaptionAbove: true, ReplyMarkup: kb, Cover: "COVER", ReplyTo: 9,
	})
	if err != nil {
		t.Fatal(err)
	}
	if f.last["protect_content"] != true || f.last["show_caption_above_media"] != true || f.last["cover"] != "COVER" {
		t.Fatalf("options missing: %+v", f.last)
	}
	if _, has := f.last["parse_mode"]; has {
		t.Fatal("entities and parse_mode are exclusive; entities win")
	}
	if f.last["caption_entities"] == nil || f.last["reply_markup"] == nil || f.last["reply_parameters"] == nil {
		t.Fatalf("options missing: %+v", f.last)
	}
}

func TestOptionsAreDroppedWhereTelegramRefusesThem(t *testing.T) {
	f, c, done := okFake(t, `{"message_id":1,"chat":{"id":5}}`)
	defer done()
	_, _ = c.SendFileOpts(context.Background(), 5, "document", "FID", "cap", SendOpts{ShowCaptionAbove: true, Cover: "C"})
	if _, has := f.last["show_caption_above_media"]; has {
		t.Fatal("document does not take show_caption_above_media")
	}
	if _, has := f.last["cover"]; has {
		t.Fatal("cover is for video only")
	}
	_, _ = c.SendFileOpts(context.Background(), 5, "sticker", "FID", "cap", SendOpts{ParseMode: "HTML"})
	if _, has := f.last["caption"]; has {
		t.Fatal("a sticker has no caption")
	}
}

func TestSendMessageOptsIsPlainByDefault(t *testing.T) {
	f, c, done := okFake(t, `{"message_id":1,"chat":{"id":5}}`)
	defer done()
	if _, err := c.SendMessageOpts(context.Background(), 5, "a < b & c", SendOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, has := f.last["parse_mode"]; has {
		t.Fatal("plain text must be sent without parse_mode")
	}
}

func TestCopyReturnsOnlyIDsAndChecksOrder(t *testing.T) {
	f, c, done := okFake(t, `{"message_id":77}`)
	defer done()
	got, err := c.CopyMessage(context.Background(), 5, -100, 12, CopyOpts{ProtectContent: true})
	if err != nil || got.MessageID != 77 || f.last["from_chat_id"] != float64(-100) || f.last["protect_content"] != true {
		t.Fatal(got, err, f.last)
	}
	if _, err := c.CopyMessages(context.Background(), 5, -100, []int64{3, 2}, false); err == nil || !strings.Contains(err.Error(), "increasing") {
		t.Fatalf("ids must be strictly increasing: %v", err)
	}
	if _, err := c.ForwardMessages(context.Background(), 5, -100, nil, false); err == nil {
		t.Fatal("zero ids must be refused")
	}
	f2, c2, done2 := okFake(t, `[{"message_id":1},{"message_id":2}]`)
	defer done2()
	ids, err := c2.CopyMessages(context.Background(), 5, -100, []int64{10, 11}, true)
	if err != nil || len(ids) != 2 || f2.last["protect_content"] != true {
		t.Fatal(ids, err, f2.last)
	}
}

func TestPinInviteAndMediaGroupExt(t *testing.T) {
	f, c, done := okFake(t, `true`)
	defer done()
	if err := c.PinChatMessage(context.Background(), 5, 9, true); err != nil || f.last["disable_notification"] != true {
		t.Fatal(err, f.last)
	}
	f3, c3, done3 := okFake(t, `{"invite_link":"https://t.me/+z","name":"n","creator":{"id":1}}`)
	defer done3()
	l, err := c3.CreateChatInviteLink(context.Background(), -100, InviteLinkOpts{Name: "n", MemberLimit: 5})
	if err != nil || l.InviteLink != "https://t.me/+z" || f3.last["member_limit"] != float64(5) {
		t.Fatal(l, err, f3.last)
	}
	f4, c4, done4 := okFake(t, `[{"message_id":1},{"message_id":2}]`)
	defer done4()
	m := []InputMediaExt{{Type: "photo", Media: "a"}, {Type: "photo", Media: "b", ShowCaptionAbove: true}}
	if _, err := c4.SendMediaGroupExt(context.Background(), 5, m, true); err != nil || f4.last["protect_content"] != true {
		t.Fatal(err, f4.last)
	}
	if _, err := c4.SendMediaGroupExt(context.Background(), 5, m[:1], false); err == nil {
		t.Fatal("one item is not an album")
	}
}

func TestExtendedUpdatesDecode(t *testing.T) {
	f := &fakeAPI{t: t, handler: func(string, map[string]any) (int, string) {
		return ok(`[{"update_id":1,"message":{"message_id":2,"chat":{"id":5,"type":"private"},"caption":"hi","caption_entities":[{"type":"bold","offset":0,"length":2}]}},
		{"update_id":2,"message_reaction":{"chat":{"id":-100,"type":"supergroup"},"message_id":4,"user":{"id":8},"date":1,"old_reaction":[],"new_reaction":[{"type":"emoji","emoji":"x"}]}}]`)
	}}
	srv, c := f.serve()
	defer srv.Close()
	ups, err := c.GetUpdates(context.Background(), 0, 1)
	if err != nil || len(ups) != 2 {
		t.Fatal(ups, err)
	}
	if e := ups[0].Message.CaptionEntities; len(e) != 1 || e[0].Type != "bold" || e[0].Length != 2 {
		t.Fatalf("%+v", e)
	}
	if r := ups[1].MessageReaction; r == nil || r.MessageID != 4 || r.NewReaction[0].Emoji != "x" {
		t.Fatalf("%+v", r)
	}
}

func TestReplyKeyboardAndUsersShared(t *testing.T) {
	var got map[string]any
	f := &fakeAPI{t: t, handler: func(method string, p map[string]any) (int, string) {
		got = p
		return ok(`{"message_id":1,"chat":{"id":1,"type":"private"}}`)
	}}
	srv, c := f.serve()
	defer srv.Close()
	no := false
	_, err := c.SendMessageOpts(context.Background(), 1, "pick", SendOpts{ParseMode: "HTML", Markup: &ReplyKeyboardMarkup{
		ResizeKeyboard: true,
		Keyboard:       [][]KeyboardButton{{{Text: "who", RequestUsers: &KeyboardButtonRequestUsers{RequestID: 3, UserIsBot: &no, MaxQuantity: 1}}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got["reply_markup"])
	for _, want := range []string{`"request_id":3`, `"user_is_bot":false`, `"max_quantity":1`, `"request_users"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("reply_markup lacks %s: %s", want, b)
		}
	}
	var m Message
	if err := json.Unmarshal([]byte(`{"message_id":9,"chat":{"id":1,"type":"private"},"users_shared":{"request_id":3,"users":[{"user_id":42,"username":"bob"}]}}`), &m); err != nil {
		t.Fatal(err)
	}
	if m.UsersShared == nil || m.UsersShared.RequestID != 3 || m.UsersShared.Users[0].UserID != 42 {
		t.Errorf("%+v", m.UsersShared)
	}
}

func TestEditMessageCaptionSendsCaptionAndKeyboard(t *testing.T) {
	f, c, done := okFake(t, `true`)
	defer done()
	kb := &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{{{Text: "x", URL: "https://t.me/x"}}}}
	if err := c.EditMessageCaption(context.Background(), 5, 9, "<b>ok</b>", kb); err != nil {
		t.Fatal(err)
	}
	if f.last["caption"] != "<b>ok</b>" || f.last["parse_mode"] != "HTML" || f.last["message_id"] != float64(9) || f.last["reply_markup"] == nil {
		t.Fatalf("bad request: %+v", f.last)
	}
	if err := c.EditMessageCaption(context.Background(), 5, 9, "c", nil); err != nil {
		t.Fatal(err)
	}
	if _, has := f.last["reply_markup"]; has {
		t.Fatal("a nil keyboard must leave the buttons alone")
	}
}
