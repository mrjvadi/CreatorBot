package agent

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/mrjvadi/tgagent/internal/audit"
	"github.com/mrjvadi/tgagent/internal/guard"
	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/policy"
)

const (
	selfID    = 1
	botID     = 100
	aliceID   = 200
	channelID = 300
)

// fakeRPC implements the parts of RPC the tests need. Methods that are not
// implemented panic through the nil embedded interface; Agent.Call recovers
// and reports an internal error, which tests treat as a failure.
type fakeRPC struct {
	RPC
	mu sync.Mutex

	// writeCalls records every state-changing RPC by method name.
	writeCalls []string
	sent       []*tg.MessagesSendMessageRequest
	callbacks  []*tg.MessagesGetBotCallbackAnswerRequest

	chats       map[int64][]tg.MessageClass // keyed by raw peer id (user id or channel id)
	historyHook func(peer tg.InputPeerClass) []tg.MessageClass
	floodOnce   string // if set, the next send returns this RPC error once
	sendCalls   int
	docBytes    []byte
	forum       fakeForum
	mediaHook   func(*tg.MessagesSendMediaRequest)
}

func (f *fakeRPC) write(name string) {
	f.mu.Lock()
	f.writeCalls = append(f.writeCalls, name)
	f.mu.Unlock()
}

func (f *fakeRPC) writes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.writeCalls...)
}

func entities() ([]tg.UserClass, []tg.ChatClass) {
	return []tg.UserClass{
			&tg.User{ID: botID, AccessHash: 11, Bot: true, Username: "TestBot", FirstName: "Test Bot"},
			&tg.User{ID: aliceID, AccessHash: 22, Username: "alice", FirstName: "Alice"},
		}, []tg.ChatClass{
			&tg.Channel{ID: channelID, AccessHash: 33, Username: "news", Title: "News", Broadcast: true},
		}
}

func (f *fakeRPC) ContactsResolveUsername(_ context.Context, r *tg.ContactsResolveUsernameRequest) (*tg.ContactsResolvedPeer, error) {
	us, cs := entities()
	res := &tg.ContactsResolvedPeer{Users: us, Chats: cs}
	switch r.Username {
	case "TestBot", "testbot":
		res.Peer = &tg.PeerUser{UserID: botID}
	case "alice":
		res.Peer = &tg.PeerUser{UserID: aliceID}
	case "news":
		res.Peer = &tg.PeerChannel{ChannelID: channelID}
	default:
		return nil, tgerr.New(400, "USERNAME_NOT_OCCUPIED")
	}
	return res, nil
}

func (f *fakeRPC) peerKey(p tg.InputPeerClass) int64 {
	switch v := p.(type) {
	case *tg.InputPeerUser:
		return v.UserID
	case *tg.InputPeerChannel:
		return v.ChannelID
	case *tg.InputPeerSelf:
		return selfID
	}
	return 0
}

func (f *fakeRPC) MessagesGetHistory(_ context.Context, r *tg.MessagesGetHistoryRequest) (tg.MessagesMessagesClass, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var msgs []tg.MessageClass
	if f.historyHook != nil {
		msgs = f.historyHook(r.Peer)
	} else {
		msgs = f.chats[f.peerKey(r.Peer)]
	}
	us, cs := entities()
	return &tg.MessagesMessages{Messages: msgs, Users: us, Chats: cs}, nil
}

func (f *fakeRPC) findMsg(id int) []tg.MessageClass {
	for _, ms := range f.chats {
		for _, m := range ms {
			if mm, ok := m.(*tg.Message); ok && mm.ID == id {
				return []tg.MessageClass{m}
			}
		}
	}
	return nil
}

func (f *fakeRPC) MessagesGetMessages(_ context.Context, ids []tg.InputMessageClass) (tg.MessagesMessagesClass, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	us, cs := entities()
	return &tg.MessagesMessages{Messages: f.findMsg(ids[0].(*tg.InputMessageID).ID), Users: us, Chats: cs}, nil
}

func (f *fakeRPC) ChannelsGetMessages(_ context.Context, r *tg.ChannelsGetMessagesRequest) (tg.MessagesMessagesClass, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	us, cs := entities()
	return &tg.MessagesChannelMessages{Messages: f.findMsg(r.ID[0].(*tg.InputMessageID).ID), Users: us, Chats: cs}, nil
}

func (f *fakeRPC) MessagesSendMessage(_ context.Context, r *tg.MessagesSendMessageRequest) (tg.UpdatesClass, error) {
	f.write("MessagesSendMessage")
	f.mu.Lock()
	f.sendCalls++
	flood := f.floodOnce
	f.floodOnce = ""
	f.sent = append(f.sent, r)
	f.mu.Unlock()
	if flood != "" {
		return nil, tgerr.New(420, flood)
	}
	return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateMessageID{ID: 777, RandomID: r.RandomID}}}, nil
}

func (f *fakeRPC) MessagesSendMedia(_ context.Context, r *tg.MessagesSendMediaRequest) (tg.UpdatesClass, error) {
	f.write("MessagesSendMedia")
	if f.mediaHook != nil {
		f.mediaHook(r)
	}
	return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateMessageID{ID: 778, RandomID: r.RandomID}}}, nil
}

func (f *fakeRPC) UploadSaveFilePart(context.Context, *tg.UploadSaveFilePartRequest) (bool, error) {
	return true, nil
}

func (f *fakeRPC) MessagesEditMessage(context.Context, *tg.MessagesEditMessageRequest) (tg.UpdatesClass, error) {
	f.write("MessagesEditMessage")
	return &tg.Updates{}, nil
}

func (f *fakeRPC) MessagesForwardMessages(context.Context, *tg.MessagesForwardMessagesRequest) (tg.UpdatesClass, error) {
	f.write("MessagesForwardMessages")
	return &tg.Updates{}, nil
}

func (f *fakeRPC) MessagesGetBotCallbackAnswer(_ context.Context, r *tg.MessagesGetBotCallbackAnswerRequest) (*tg.MessagesBotCallbackAnswer, error) {
	f.write("MessagesGetBotCallbackAnswer")
	f.mu.Lock()
	f.callbacks = append(f.callbacks, r)
	f.mu.Unlock()
	ans := &tg.MessagesBotCallbackAnswer{}
	ans.SetMessage("clicked!")
	return ans, nil
}

func (f *fakeRPC) MessagesReadHistory(context.Context, *tg.MessagesReadHistoryRequest) (*tg.MessagesAffectedMessages, error) {
	f.write("MessagesReadHistory")
	return &tg.MessagesAffectedMessages{}, nil
}

func (f *fakeRPC) ChannelsReadHistory(context.Context, *tg.ChannelsReadHistoryRequest) (bool, error) {
	f.write("ChannelsReadHistory")
	return true, nil
}

func (f *fakeRPC) ChannelsJoinChannel(context.Context, tg.InputChannelClass) (tg.MessagesChatInviteJoinResultClass, error) {
	f.write("ChannelsJoinChannel")
	return &tg.MessagesChatInviteJoinResultOk{Updates: &tg.Updates{}}, nil
}

func (f *fakeRPC) ChannelsLeaveChannel(context.Context, tg.InputChannelClass) (tg.UpdatesClass, error) {
	f.write("ChannelsLeaveChannel")
	return &tg.Updates{}, nil
}

func (f *fakeRPC) MessagesImportChatInvite(context.Context, string) (tg.MessagesChatInviteJoinResultClass, error) {
	f.write("MessagesImportChatInvite")
	return &tg.MessagesChatInviteJoinResultOk{Updates: &tg.Updates{}}, nil
}

func (f *fakeRPC) MessagesDeleteChatUser(context.Context, *tg.MessagesDeleteChatUserRequest) (tg.UpdatesClass, error) {
	f.write("MessagesDeleteChatUser")
	return &tg.Updates{}, nil
}

func (f *fakeRPC) MessagesSendBotRequestedPeer(context.Context, *tg.MessagesSendBotRequestedPeerRequest) (tg.UpdatesClass, error) {
	f.write("MessagesSendBotRequestedPeer")
	return &tg.Updates{}, nil
}

func (f *fakeRPC) UploadGetFile(_ context.Context, r *tg.UploadGetFileRequest) (tg.UploadFileClass, error) {
	b := f.docBytes
	if r.Offset >= int64(len(b)) {
		b = nil
	} else {
		b = b[r.Offset:]
	}
	if len(b) > r.Limit {
		b = b[:r.Limit]
	}
	return &tg.UploadFile{Type: &tg.StorageFileUnknown{}, Bytes: b}, nil
}

// ---- builders ----

func botMsg(id int, text string, markup tg.ReplyMarkupClass) *tg.Message {
	m := &tg.Message{ID: id, Date: 1700000000, Message: text, PeerID: &tg.PeerUser{UserID: botID}, FromID: &tg.PeerUser{UserID: botID}}
	if markup != nil {
		m.ReplyMarkup = markup
	}
	return m
}

func inlineKB(rows ...[]tg.KeyboardButtonClass) *tg.ReplyInlineMarkup {
	var rs []tg.KeyboardButtonRow
	for _, r := range rows {
		rs = append(rs, tg.KeyboardButtonRow{Buttons: r})
	}
	return &tg.ReplyInlineMarkup{Rows: rs}
}

type env struct {
	a    *Agent
	f    *fakeRPC
	home home.Home
}

func newEnv(t *testing.T, policyJSON string) *env {
	t.Helper()
	h := home.Home{Dir: t.TempDir()}
	if policyJSON == "" {
		policyJSON = `{"write_allow":["me","@TestBot"]}`
	}
	if policyJSON == "default" {
		policyJSON = ""
	}
	if policyJSON != "" {
		if err := os.WriteFile(h.Path(policy.FileName), []byte(policyJSON), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pol, err := policy.Load(h)
	if err != nil {
		t.Fatal(err)
	}
	g := guard.New(60 * time.Second)
	g.Rates = map[guard.Class]guard.Rate{guard.Read: {Burst: 1000, Every: time.Millisecond}, guard.Write: {Burst: 1000, Every: time.Millisecond}}
	g.Jitter = func(time.Duration) time.Duration { return 0 }
	g.Sleep = func(ctx context.Context, d time.Duration) error {
		if d > 5*time.Millisecond {
			d = 5 * time.Millisecond // never really sleep long in tests
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
			return nil
		}
	}
	f := &fakeRPC{chats: map[int64][]tg.MessageClass{}}
	a := New(Config{RPC: f, Self: SelfInfo{ID: selfID, Username: "me_user"}, Policy: pol, Home: h, Guard: g,
		Recipients: guard.NewRecipients(h, pol.MaxRecipients()), Audit: audit.New(h), PollInterval: 10 * time.Millisecond})
	return &env{a: a, f: f, home: h}
}

func (e *env) call(t *testing.T, tool, args string) (map[string]any, map[string]any) {
	t.Helper()
	out, terr := e.a.Call(context.Background(), tool, json.RawMessage(args))
	if terr != nil {
		raw, _ := json.Marshal(terr)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		return nil, m
	}
	return out.(map[string]any), nil
}

// ---- forum topics ----

type fakeForum struct {
	topics  []*tg.ForumTopic
	created []*tg.MessagesCreateForumTopicRequest
	getErr  error
	crErr   error
	pages   int
}

func (f *fakeRPC) MessagesGetForumTopics(_ context.Context, r *tg.MessagesGetForumTopicsRequest) (*tg.MessagesForumTopics, error) {
	f.forum.pages++
	if f.forum.getErr != nil {
		return nil, f.forum.getErr
	}
	// Two topics per page, ordered; OffsetTopic is the id of the last one seen.
	var out []tg.ForumTopicClass
	var msgs []tg.MessageClass
	started := r.OffsetTopic == 0
	for _, t := range f.forum.topics {
		if !started {
			if t.ID == r.OffsetTopic {
				started = true
			}
			continue
		}
		if len(out) == 2 {
			break
		}
		out = append(out, t)
		msgs = append(msgs, &tg.Message{ID: t.TopMessage, Date: 1700000000 + t.ID})
	}
	us, cs := entities()
	return &tg.MessagesForumTopics{Count: len(f.forum.topics), Topics: out, Messages: msgs, Users: us, Chats: cs}, nil
}

func (f *fakeRPC) MessagesCreateForumTopic(_ context.Context, r *tg.MessagesCreateForumTopicRequest) (tg.UpdatesClass, error) {
	f.write("MessagesCreateForumTopic")
	if f.forum.crErr != nil {
		return nil, f.forum.crErr
	}
	f.forum.created = append(f.forum.created, r)
	id := 900 + len(f.forum.created)
	f.forum.topics = append(f.forum.topics, &tg.ForumTopic{ID: id, Title: r.Title, TopMessage: id})
	return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateMessageID{ID: id, RandomID: r.RandomID}}}, nil
}
