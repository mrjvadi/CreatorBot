package agent

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/gotd/td/tg"

	"github.com/mrjvadi/tgagent/internal/toolerr"
)

func TestDefaultPolicyRefusesBots(t *testing.T) {
	e := newEnv(t, "default")
	_, errm := e.call(t, "send_message", `{"peer":"@TestBot","text":"hi"}`)
	if code(errm) != toolerr.PolicyRefused || !strings.Contains(errm["message"].(string), `"@TestBot"`) {
		t.Fatalf("%v", errm)
	}
	if _, errm := e.call(t, "send_message", `{"peer":"me","text":"n"}`); errm != nil {
		t.Fatal(errm)
	}
}

// Content read from a private chat must not be forwardable to a bot that is
// not allowed, even though reads are unrestricted.
func TestForwardFromPrivateChatToDisallowedBotRefused(t *testing.T) {
	e := newEnv(t, `{"write_allow":["me"]}`)
	am := botMsg(50, "private", nil)
	am.PeerID, am.FromID = &tg.PeerUser{UserID: aliceID}, &tg.PeerUser{UserID: aliceID}
	e.f.chats[aliceID] = []tg.MessageClass{am}
	_, errm := e.call(t, "forward_messages", `{"from_peer":"@alice","to_peer":"@TestBot","message_ids":[50]}`)
	if code(errm) != toolerr.PolicyRefused || len(e.f.writes()) != 0 {
		t.Fatalf("%v %v", errm, e.f.writes())
	}
	// Allowed destination works.
	e2 := newEnv(t, `{"write_allow":["me","@TestBot"]}`)
	e2.f.chats[aliceID] = []tg.MessageClass{am}
	if _, errm := e2.call(t, "forward_messages", `{"from_peer":"@alice","to_peer":"@TestBot","message_ids":[50]}`); errm != nil {
		t.Fatal(errm)
	}
}

// No tool may modify policy.json: run every tool and compare the file.
func TestNoToolEditsPolicyFile(t *testing.T) {
	const pol = `{"write_allow":["*"]}`
	e := newEnv(t, pol)
	e.f.chats[botID] = []tg.MessageClass{botMsg(10, "x", sampleMarkup())}
	args := map[string]string{
		"get_me": `{}`, "list_dialogs": `{}`, "unread": `{}`, "resolve": `{"peer":"@TestBot"}`,
		"read_messages": `{"peer":"@TestBot"}`, "get_message": `{"peer":"@TestBot","id":10}`,
		"search_messages": `{"peer":"@TestBot","query":"x"}`, "search_global": `{"query":"x"}`,
		"wait_for_message": `{"peer":"@TestBot","timeout_seconds":1,"after_id":10}`,
		"download_media":   `{"peer":"@TestBot","message_id":10}`, "channel_info": `{"peer":"@news"}`,
		"send_message":         `{"peer":"@TestBot","text":"policy.json"}`,
		"send_file":            `{"peer":"@TestBot","path":"` + e.home.Path("policy.json") + `"}`,
		"edit_message":         `{"peer":"@TestBot","message_id":10,"text":"x"}`,
		"forward_messages":     `{"from_peer":"@TestBot","to_peer":"@TestBot","message_ids":[10]}`,
		"click_button":         `{"peer":"@TestBot","message_id":10,"text":"Help"}`,
		"press_reply_keyboard": `{"peer":"@TestBot","text":"x"}`, "mark_read": `{"peer":"@TestBot"}`,
		"ensure_topic": `{"peer":"@news","title":"t"}`,
		"join":         `{"target":"@news"}`, "leave": `{"peer":"@news"}`,
		"search_emoji_sets": `{"query":"cat"}`, "search_custom_emoji": `{"emoticon":"x"}`, "featured_emoji_sets": `{}`,
	}
	for _, ti := range e.a.Tools() {
		a, ok := args[ti.Name]
		if !ok {
			t.Fatalf("tool %s not covered", ti.Name)
		}
		e.call(t, ti.Name, a)
	}
	got, err := os.ReadFile(e.home.Path("policy.json"))
	if err != nil || string(got) != pol {
		t.Fatalf("policy.json changed: %q %v", got, err)
	}
}

// Real shape from Saved Messages: out=false, from and peer are the account.
func selfMsg(id int, text string) *tg.Message {
	return &tg.Message{ID: id, Date: 1700000000, Message: text, Out: false,
		PeerID: &tg.PeerUser{UserID: selfID}, FromID: &tg.PeerUser{UserID: selfID}}
}

func TestSavedMessagesOwnMessagesAreOutAndEditable(t *testing.T) {
	e := newEnv(t, `{"write_allow":["me"]}`)
	e.f.chats[selfID] = []tg.MessageClass{selfMsg(5, "note to self")}
	out, errm := e.call(t, "read_messages", `{"peer":"me"}`)
	out = mustOK(t, out, errm)
	raw, _ := json.Marshal(out["messages"])
	var msgs []Message
	json.Unmarshal(raw, &msgs)
	if len(msgs) != 1 || !msgs[0].Out || msgs[0].Sender == nil || msgs[0].Sender.ID != selfID {
		t.Fatalf("own message must read as out: %+v", msgs)
	}
	if _, errm := e.call(t, "edit_message", `{"peer":"me","message_id":5,"text":"edited"}`); errm != nil {
		t.Fatalf("edit of own saved message refused: %v", errm)
	}
	if w := e.f.writes(); len(w) != 1 || w[0] != "MessagesEditMessage" {
		t.Fatalf("%v", w)
	}
}

func TestEditRefusesSomeoneElsesMessage(t *testing.T) {
	e := newEnv(t, "")
	e.f.chats[botID] = []tg.MessageClass{botMsg(10, "from the bot", nil)}
	_, errm := e.call(t, "edit_message", `{"peer":"@TestBot","message_id":10,"text":"x"}`)
	if code(errm) != toolerr.InvalidInput || len(e.f.writes()) != 0 {
		t.Fatalf("%v %v", errm, e.f.writes())
	}
}

// forwardedToSaved sets fwd_from through the setter, which also sets the flag
// bit, as a decoded message from Telegram has it.
func forwardedToSaved() *tg.Message {
	m := &tg.Message{PeerID: &tg.PeerUser{UserID: selfID}}
	m.SetFwdFrom(tg.MessageFwdHeader{FromID: &tg.PeerUser{UserID: 42}})
	return m
}

func TestOwnershipRule(t *testing.T) {
	r := NewResolver(nil, selfID)
	cases := []struct {
		name string
		m    *tg.Message
		own  bool
	}{
		{"out flag", &tg.Message{Out: true}, true},
		{"from self, out=false (saved messages)", selfMsg(1, "x"), true},
		{"from bot", botMsg(1, "x", nil), false},
		{"supergroup message sent as self", &tg.Message{FromID: &tg.PeerUser{UserID: selfID}, PeerID: &tg.PeerChannel{ChannelID: channelID}}, true},
		{"broadcast post by the account (out set)", &tg.Message{Out: true, Post: true, PeerID: &tg.PeerChannel{ChannelID: channelID}}, true},
		{"broadcast post by someone else", &tg.Message{Post: true, PostAuthor: "Somebody", PeerID: &tg.PeerChannel{ChannelID: channelID}}, false},
		{"anonymous post as the channel", &tg.Message{FromID: &tg.PeerChannel{ChannelID: channelID}, PeerID: &tg.PeerChannel{ChannelID: channelID}}, false},
		{"post_author naming the account is not trusted", &tg.Message{Post: true, PostAuthor: "me_user"}, false},
		// The shape real Telegram returned on 2026-11-07: no from_id at all in Saved Messages.
		{"saved messages without from_id (live shape)", &tg.Message{PeerID: &tg.PeerUser{UserID: selfID}}, true},
		{"forwarded into saved messages", forwardedToSaved(), false},
		{"private chat with someone, no from_id", &tg.Message{PeerID: &tg.PeerUser{UserID: 42}}, false},
	}
	for _, c := range cases {
		if got := r.isOwn(c.m); got != c.own {
			t.Errorf("%s: own=%v want %v", c.name, got, c.own)
		}
	}
}

// The test's own message must not be returned as the bot's reply.
func TestWaitIgnoresTheAccountsOwnMessageEvenWithoutOutFlag(t *testing.T) {
	e := newEnv(t, "")
	own := botMsg(11, "/start", nil)
	own.FromID = &tg.PeerUser{UserID: selfID} // out=false, from self
	reply := botMsg(12, "Welcome", nil)
	m1 := botMsg(10, "old", nil)
	calls := 0
	e.f.historyHook = func(tg.InputPeerClass) []tg.MessageClass {
		calls++
		switch {
		case calls <= 1:
			return []tg.MessageClass{m1}
		case calls == 2:
			return []tg.MessageClass{own, m1} // we just sent /start; nothing from the bot yet
		default:
			return []tg.MessageClass{reply, own, m1}
		}
	}
	out, errm := e.call(t, "wait_for_message", `{"peer":"@TestBot","after_id":10,"timeout_seconds":5}`)
	out = mustOK(t, out, errm)
	raw, _ := json.Marshal(out["message"])
	if out["event"] != "new" || !strings.Contains(string(raw), "Welcome") || strings.Contains(string(raw), "/start") {
		t.Fatalf("returned the wrong message: %v", out)
	}
	// An edit of our own message (out=false, from self) is not an incoming event either.
	e2 := newEnv(t, "")
	calls = 0
	own2 := botMsg(11, "/start", nil)
	own2.FromID = &tg.PeerUser{UserID: selfID}
	e2.f.historyHook = func(tg.InputPeerClass) []tg.MessageClass {
		calls++
		if calls > 1 {
			own2.EditDate = 1700000200
		}
		return []tg.MessageClass{own2}
	}
	out, errm = e2.call(t, "wait_for_message", `{"peer":"@TestBot","after_id":11,"timeout_seconds":1}`)
	out = mustOK(t, out, errm)
	if out["timed_out"] != true {
		t.Fatalf("own edit treated as incoming: %v", out)
	}
}
