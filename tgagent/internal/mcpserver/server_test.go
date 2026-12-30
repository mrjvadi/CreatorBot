package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mrjvadi/tgagent/internal/agent"
	"github.com/mrjvadi/tgagent/internal/audit"
	"github.com/mrjvadi/tgagent/internal/guard"
	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/policy"
)

type fakeRPC struct {
	agent.RPC
	sends int
}

func (f *fakeRPC) ContactsResolveUsername(_ context.Context, r *tg.ContactsResolveUsernameRequest) (*tg.ContactsResolvedPeer, error) {
	id := int64(200)
	bot := r.Username == "TestBot"
	if bot {
		id = 100
	}
	return &tg.ContactsResolvedPeer{Peer: &tg.PeerUser{UserID: id},
		Users: []tg.UserClass{&tg.User{ID: id, AccessHash: 5, Bot: bot, Username: r.Username}}}, nil
}

func (f *fakeRPC) MessagesGetHistory(context.Context, *tg.MessagesGetHistoryRequest) (tg.MessagesMessagesClass, error) {
	return &tg.MessagesMessages{Messages: []tg.MessageClass{
		&tg.Message{ID: 1, Message: "hello from bot", PeerID: &tg.PeerUser{UserID: 100}, FromID: &tg.PeerUser{UserID: 100}}}}, nil
}

func (f *fakeRPC) MessagesSendMessage(_ context.Context, r *tg.MessagesSendMessageRequest) (tg.UpdatesClass, error) {
	f.sends++
	return &tg.UpdateShortSentMessage{ID: 9}, nil
}

func connect(t *testing.T) (*mcp.ClientSession, *fakeRPC) {
	t.Helper()
	h := home.Home{Dir: t.TempDir()}
	if err := os.WriteFile(h.Path(policy.FileName), []byte(`{"write_allow":["me","@TestBot"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	pol, err := policy.Load(h)
	if err != nil {
		t.Fatal(err)
	}
	g := guard.New(time.Minute)
	f := &fakeRPC{}
	a := agent.New(agent.Config{RPC: f, Self: agent.SelfInfo{ID: 1}, Policy: pol, Home: h, Guard: g,
		Recipients: guard.NewRecipients(h, 10), Audit: audit.New(h)})
	srv := New(a, "test")
	ct, st := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs, f
}

func text(t *testing.T, r *mcp.CallToolResult) map[string]any {
	t.Helper()
	if len(r.Content) != 1 {
		t.Fatalf("content: %+v", r.Content)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(r.Content[0].(*mcp.TextContent).Text), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestListAndCallTools(t *testing.T) {
	cs, f := connect(t)
	ctx := context.Background()
	lt, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]*mcp.Tool{}
	for _, tl := range lt.Tools {
		names[tl.Name] = tl
	}
	for _, want := range []string{"get_me", "list_dialogs", "resolve", "read_messages", "get_message", "search_messages",
		"search_global", "unread", "wait_for_message", "download_media", "channel_info", "send_message", "send_file",
		"edit_message", "forward_messages", "click_button", "press_reply_keyboard", "mark_read", "join", "leave"} {
		if names[want] == nil {
			t.Errorf("tool %s not listed", want)
		}
	}
	for _, bad := range []string{"login", "logout", "raw", "invoke", "delete_messages", "delete_history"} {
		if names[bad] != nil {
			t.Errorf("forbidden tool %s is exposed", bad)
		}
	}
	if !names["read_messages"].Annotations.ReadOnlyHint || names["send_message"].Annotations.ReadOnlyHint {
		t.Error("read-only annotations wrong")
	}
	if !strings.Contains(names["read_messages"].Description, "UNTRUSTED") {
		t.Error("read tool description must warn about untrusted data")
	}

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "read_messages", Arguments: map[string]any{"peer": "@TestBot", "limit": 5}})
	if err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	m := text(t, res)
	if m["untrusted"] != true || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "hello from bot") {
		t.Fatalf("%v", m)
	}

	// An allowed write goes through; a refused one is a structured tool error.
	res, _ = cs.CallTool(ctx, &mcp.CallToolParams{Name: "send_message", Arguments: map[string]any{"peer": "@TestBot", "text": "hi"}})
	if res.IsError || text(t, res)["message_id"] != float64(9) {
		t.Fatalf("%+v", res)
	}
	res, _ = cs.CallTool(ctx, &mcp.CallToolParams{Name: "send_message", Arguments: map[string]any{"peer": "@alice", "text": "hi"}})
	if !res.IsError {
		t.Fatal("write to a person must be an error result")
	}
	e := text(t, res)["error"].(map[string]any)
	if e["code"] != "policy_refused" || f.sends != 1 {
		t.Fatalf("%v sends=%d", e, f.sends)
	}
}
