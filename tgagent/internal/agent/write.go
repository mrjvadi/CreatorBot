package agent

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/gotd/td/telegram/message/entity"
	"github.com/gotd/td/telegram/message/html"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/mrjvadi/tgagent/internal/policy"
	"github.com/mrjvadi/tgagent/internal/toolerr"
)

const maxTextLen = 4096

// grant is proof that the write policy (and the recipient cap) passed for one
// peer. It can only be created by authorize*, and every function that changes
// anything on Telegram requires one, so no write tool can skip the policy.
type grant struct {
	peer Peer
	ok   bool
}

// authorize checks the write policy for p and, when countRecipient is set,
// reserves a slot in the daily distinct-recipient cap.
func (a *Agent) authorize(ctx context.Context, p Peer, countRecipient bool) (grant, error) {
	a.note(ctx, p.Label(), 0)
	if err := a.policy().AllowWrite(p.Target()); err != nil {
		return grant{}, err
	}
	if countRecipient && !p.IsSelf {
		if err := a.cfg.Recipients.ReserveMax(p.ID, a.policy().MaxRecipients()); err != nil {
			return grant{}, err
		}
	}
	return grant{peer: p, ok: true}, nil
}

// authorizeInvite checks the policy for joining via a private invite link.
func (a *Agent) authorizeInvite(ctx context.Context, hash string) (grant, error) {
	a.note(ctx, "invite", 0)
	if err := a.policy().AllowWrite(policy.Target{Kind: policy.KindInvite, Invite: hash}); err != nil {
		return grant{}, err
	}
	return grant{ok: true}, nil
}

func (g grant) must() {
	if !g.ok {
		panic("write attempted without policy grant")
	}
}

func randomID() int64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return int64(binary.LittleEndian.Uint64(b[:]))
}

func buildText(text string, asHTML bool) (string, []tg.MessageEntityClass, error) {
	if strings.TrimSpace(text) == "" {
		return "", nil, toolerr.New(toolerr.InvalidInput, "text is empty")
	}
	if !asHTML {
		if utf8.RuneCountInString(text) > maxTextLen {
			return "", nil, toolerr.New(toolerr.InvalidInput, "text is longer than %d characters", maxTextLen)
		}
		return text, nil, nil
	}
	var eb entity.Builder
	if err := html.HTML(strings.NewReader(text), &eb, html.Options{}); err != nil {
		return "", nil, toolerr.New(toolerr.InvalidInput, "html does not parse")
	}
	t, ents := eb.Complete()
	if utf8.RuneCountInString(t) > maxTextLen {
		return "", nil, toolerr.New(toolerr.InvalidInput, "text is longer than %d characters", maxTextLen)
	}
	return t, ents, nil
}

// sentID extracts the new message id from an updates response.
func (a *Agent) sentID(u tg.UpdatesClass, randomID int64) int {
	switch v := u.(type) {
	case *tg.UpdateShortSentMessage:
		return v.ID
	case *tg.Updates:
		a.R.Observe(v.Users, v.Chats)
		return a.idFromUpdates(v.Updates, randomID)
	case *tg.UpdatesCombined:
		a.R.Observe(v.Users, v.Chats)
		return a.idFromUpdates(v.Updates, randomID)
	}
	return 0
}

func (a *Agent) idFromUpdates(ups []tg.UpdateClass, randomID int64) int {
	fallback := 0
	for _, u := range ups {
		switch v := u.(type) {
		case *tg.UpdateMessageID:
			if v.RandomID == randomID {
				return v.ID
			}
		case *tg.UpdateNewMessage:
			if m, ok := v.Message.(*tg.Message); ok && a.R.isOwn(m) {
				fallback = m.ID
			}
		case *tg.UpdateNewChannelMessage:
			if m, ok := v.Message.(*tg.Message); ok && a.R.isOwn(m) {
				fallback = m.ID
			}
		}
	}
	return fallback
}

// replyTo builds the reply target. A forum topic is addressed by replying to
// the topic's first message (whose id is the topic id); when a real reply
// inside the topic is wanted, the topic goes into top_msg_id instead.
func replyTo(id, topic int) tg.InputReplyToClass {
	switch {
	case id <= 0 && topic <= 0:
		return nil
	case topic <= 0:
		return &tg.InputReplyToMessage{ReplyToMsgID: id}
	case id <= 0 || id == topic:
		return &tg.InputReplyToMessage{ReplyToMsgID: topic}
	}
	r := &tg.InputReplyToMessage{ReplyToMsgID: id}
	r.SetTopMsgID(topic)
	return r
}

// checkTopic validates the optional topic argument against the peer.
func checkTopic(p Peer, topic int) error {
	if topic < 0 {
		return toolerr.New(toolerr.InvalidInput, "topic must be a positive topic id")
	}
	if topic > 0 && p.Channel == nil {
		return toolerr.New(toolerr.InvalidInput, "topic only works in a forum group (supergroup with topics)")
	}
	return nil
}

// sendText is the only place plain messages are sent.
func (a *Agent) sendText(ctx context.Context, g grant, text string, ents []tg.MessageEntityClass, reply, topic int) (int, error) {
	g.must()
	rid := randomID()
	req := &tg.MessagesSendMessageRequest{Peer: g.peer.Input, Message: text, RandomID: rid, Entities: ents}
	if r := replyTo(reply, topic); r != nil {
		req.ReplyTo = r
	}
	var upd tg.UpdatesClass
	if err := a.do(ctx, func() (e error) { upd, e = a.cfg.RPC.MessagesSendMessage(ctx, req); return }); err != nil {
		return 0, err
	}
	id := a.sentID(upd, rid)
	a.note(ctx, "", id)
	return id, nil
}

type sendMessageIn struct {
	Peer    string `json:"peer" jsonschema:"one recipient: @username, numeric id, t.me link or 'me' (Saved Messages)"`
	Text    string `json:"text" jsonschema:"message text, max 4096 characters"`
	ReplyTo int    `json:"reply_to,omitempty" jsonschema:"message id to reply to"`
	HTML    bool   `json:"html,omitempty" jsonschema:"parse text as Telegram HTML (b, i, code, pre, a)"`
	Topic   int    `json:"topic,omitempty" jsonschema:"forum topic id to post into (supergroups with topics only)"`
}

func toolSendMessage(ctx context.Context, a *Agent, in sendMessageIn) (any, error) {
	text, ents, err := buildText(in.Text, in.HTML)
	if err != nil {
		return nil, err
	}
	p, err := a.resolve(ctx, in.Peer)
	if err != nil {
		return nil, err
	}
	if err := checkTopic(p, in.Topic); err != nil {
		return nil, err
	}
	g, err := a.authorize(ctx, p, true)
	if err != nil {
		return nil, err
	}
	id, err := a.sendText(ctx, g, text, ents, in.ReplyTo, in.Topic)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "message_id": id, "peer": p}, nil
}

// ---- send_file ----

type sendFileIn struct {
	Peer       string `json:"peer"`
	Path       string `json:"path" jsonschema:"file inside TGAGENT_HOME/outbox (or a directory listed in policy.json send_file_dirs)"`
	Caption    string `json:"caption,omitempty"`
	HTML       bool   `json:"html,omitempty" jsonschema:"parse caption as Telegram HTML"`
	AsDocument bool   `json:"as_document,omitempty" jsonschema:"send images as files instead of photos"`
	Topic      int    `json:"topic,omitempty" jsonschema:"forum topic id to post into (supergroups with topics only)"`
	Silent     bool   `json:"silent,omitempty" jsonschema:"send without a notification sound"`
}

// allowedFile resolves symlinks and requires the file to live under an
// allowed directory, so a prompt-injected agent cannot upload ~/.ssh or the
// session key to a bot.
func (a *Agent) allowedFile(path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", toolerr.New(toolerr.NotFound, "file not found")
	}
	real, _ = filepath.Abs(real)
	dirs := append([]string{a.cfg.Home.Path("outbox")}, a.policy().SendFileDirs...)
	for _, d := range dirs {
		rd, err := filepath.EvalSymlinks(d)
		if err != nil {
			continue
		}
		rd, _ = filepath.Abs(rd)
		if rel, err := filepath.Rel(rd, real); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return real, nil
		}
	}
	return "", toolerr.New(toolerr.PolicyRefused,
		"file is outside the allowed upload directories; put it in %s or list a directory in send_file_dirs in %s",
		a.cfg.Home.Path("outbox"), a.policy().Path())
}

func toolSendFile(ctx context.Context, a *Agent, in sendFileIn) (any, error) {
	var caption string
	var ents []tg.MessageEntityClass
	if in.Caption != "" {
		var err error
		if caption, ents, err = buildText(in.Caption, in.HTML); err != nil {
			return nil, err
		}
	}
	p, err := a.resolve(ctx, in.Peer)
	if err != nil {
		return nil, err
	}
	if err := checkTopic(p, in.Topic); err != nil {
		return nil, err
	}
	g, err := a.authorize(ctx, p, true)
	if err != nil {
		return nil, err
	}
	real, err := a.allowedFile(in.Path)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(real)
	if err != nil || st.IsDir() {
		return nil, toolerr.New(toolerr.NotFound, "not a regular file")
	}
	if st.Size() > a.cfg.MaxDownload {
		return nil, toolerr.New(toolerr.InvalidInput, "file is larger than the %d byte cap", a.cfg.MaxDownload)
	}
	return a.sendFile(ctx, g, real, caption, ents, in.AsDocument, in.Topic, in.Silent)
}

func (a *Agent) sendFile(ctx context.Context, g grant, path, caption string, ents []tg.MessageEntityClass, asDoc bool, topic int, silent bool) (any, error) {
	g.must()
	var up tg.InputFileClass
	if err := a.do(ctx, func() (e error) {
		up, e = uploader.NewUploader(a.cfg.RPC).FromPath(ctx, path)
		return
	}); err != nil {
		return nil, err
	}
	mt := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	if mt == "" {
		mt = "application/octet-stream"
	}
	var media tg.InputMediaClass
	switch {
	case !asDoc && (mt == "image/jpeg" || mt == "image/png"):
		media = &tg.InputMediaUploadedPhoto{File: up}
	default:
		media = &tg.InputMediaUploadedDocument{File: up, MimeType: mt, ForceFile: asDoc,
			Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: filepath.Base(path)}}}
	}
	rid := randomID()
	var upd tg.UpdatesClass
	err := a.do(ctx, func() (e error) {
		req := &tg.MessagesSendMediaRequest{Peer: g.peer.Input, Media: media,
			Message: caption, Entities: ents, RandomID: rid, Silent: silent}
		if r := replyTo(0, topic); r != nil {
			req.ReplyTo = r
		}
		upd, e = a.cfg.RPC.MessagesSendMedia(ctx, req)
		return
	})
	if err != nil {
		return nil, err
	}
	id := a.sentID(upd, rid)
	a.note(ctx, "", id)
	return map[string]any{"ok": true, "message_id": id, "peer": g.peer}, nil
}

// ---- edit_message ----

type editMessageIn struct {
	Peer      string `json:"peer"`
	MessageID int    `json:"message_id"`
	Text      string `json:"text"`
	HTML      bool   `json:"html,omitempty"`
}

func toolEditMessage(ctx context.Context, a *Agent, in editMessageIn) (any, error) {
	text, ents, err := buildText(in.Text, in.HTML)
	if err != nil {
		return nil, err
	}
	p, err := a.resolve(ctx, in.Peer)
	if err != nil {
		return nil, err
	}
	g, err := a.authorize(ctx, p, false)
	if err != nil {
		return nil, err
	}
	m, err := a.fetchMessage(ctx, p, in.MessageID)
	if err != nil {
		return nil, err
	}
	if !a.R.isOwn(m) {
		return nil, toolerr.New(toolerr.InvalidInput, "only your own messages can be edited")
	}
	a.note(ctx, "", in.MessageID)
	g.must()
	req := &tg.MessagesEditMessageRequest{Peer: p.Input, ID: in.MessageID, Entities: ents}
	req.SetMessage(text)
	if err := a.do(ctx, func() (e error) { _, e = a.cfg.RPC.MessagesEditMessage(ctx, req); return }); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "message_id": in.MessageID}, nil
}

// ---- forward_messages ----

type forwardIn struct {
	FromPeer   string `json:"from_peer"`
	To         string `json:"to_peer" jsonschema:"the single destination"`
	MessageIDs []int  `json:"message_ids" jsonschema:"1 to 20 message ids"`
}

func toolForward(ctx context.Context, a *Agent, in forwardIn) (any, error) {
	if n := len(in.MessageIDs); n == 0 || n > 20 {
		return nil, toolerr.New(toolerr.InvalidInput, "message_ids must contain 1 to 20 ids")
	}
	for _, id := range in.MessageIDs {
		if id <= 0 {
			return nil, toolerr.New(toolerr.InvalidInput, "message ids must be positive")
		}
	}
	from, err := a.resolve(ctx, in.FromPeer)
	if err != nil {
		return nil, err
	}
	to, err := a.resolve(ctx, in.To)
	if err != nil {
		return nil, err
	}
	g, err := a.authorize(ctx, to, true)
	if err != nil {
		return nil, err
	}
	g.must()
	ids := append([]int(nil), in.MessageIDs...)
	rids := make([]int64, len(ids))
	for i := range rids {
		rids[i] = randomID()
	}
	var upd tg.UpdatesClass
	err = a.do(ctx, func() (e error) {
		upd, e = a.cfg.RPC.MessagesForwardMessages(ctx, &tg.MessagesForwardMessagesRequest{
			FromPeer: from.Input, ToPeer: to.Input, ID: ids, RandomID: rids})
		return
	})
	if err != nil {
		return nil, err
	}
	var newIDs []int
	if u, ok := upd.(*tg.Updates); ok {
		a.R.Observe(u.Users, u.Chats)
		for _, x := range u.Updates {
			if v, ok := x.(*tg.UpdateMessageID); ok {
				newIDs = append(newIDs, v.ID)
			}
		}
	}
	return map[string]any{"ok": true, "new_message_ids": newIDs, "peer": to}, nil
}

// ---- click_button / press_reply_keyboard ----

type clickIn struct {
	Peer      string `json:"peer"`
	MessageID int    `json:"message_id"`
	Row       *int   `json:"row,omitempty" jsonschema:"zero-based row"`
	Col       *int   `json:"col,omitempty" jsonschema:"zero-based column"`
	Text      string `json:"text,omitempty" jsonschema:"exact button text (alternative to row/col)"`
}

func toolClickButton(ctx context.Context, a *Agent, in clickIn) (any, error) {
	p, err := a.resolve(ctx, in.Peer)
	if err != nil {
		return nil, err
	}
	g, err := a.authorize(ctx, p, false)
	if err != nil {
		return nil, err
	}
	m, err := a.fetchMessage(ctx, p, in.MessageID)
	if err != nil {
		return nil, err
	}
	a.note(ctx, "", in.MessageID)
	cm, _ := a.R.convertMessage(m)
	if cm.Markup == nil || cm.Markup.Kind != "inline" {
		return nil, toolerr.New(toolerr.NotFound, "message has no inline keyboard (for reply keyboards use press_reply_keyboard)")
	}
	btn, err := FindButton(cm.Markup, in.Row, in.Col, in.Text)
	if err != nil {
		return nil, err
	}
	raw, _ := rawButton(m.ReplyMarkup, btn.Row, btn.Col)
	switch b := raw.(type) {
	case *tg.KeyboardButtonCallback:
		if b.RequiresPassword {
			return nil, toolerr.New(toolerr.Unsupported, "this button requires the 2FA password; refused")
		}
		return a.callback(ctx, g, in.MessageID, b.Data, btn)
	case *tg.KeyboardButtonURL:
		return map[string]any{"ok": true, "kind": "url", "url": b.URL, "opened": false, "button": btn}, nil
	case *tg.KeyboardButtonURLAuth:
		return map[string]any{"ok": true, "kind": "url_auth", "url": b.URL, "opened": false, "button": btn}, nil
	case *tg.KeyboardButtonWebView:
		return map[string]any{"ok": true, "kind": "web_app", "url": b.URL, "opened": false, "button": btn}, nil
	case *tg.KeyboardButtonSimpleWebView:
		return map[string]any{"ok": true, "kind": "web_app", "url": b.URL, "opened": false, "button": btn}, nil
	case *tg.KeyboardButtonCopy:
		return map[string]any{"ok": true, "kind": "copy", "copy_text": b.CopyText, "button": btn}, nil
	case *tg.KeyboardButtonSwitchInline:
		return nil, toolerr.New(toolerr.Unsupported, "switch-inline buttons are refused (they would open another chat with a query)")
	case *tg.KeyboardButtonBuy:
		return nil, toolerr.New(toolerr.Unsupported, "payment buttons are refused")
	default:
		return nil, toolerr.New(toolerr.Unsupported, "button kind %q cannot be clicked", btn.Kind)
	}
}

func (a *Agent) callback(ctx context.Context, g grant, msgID int, data []byte, btn Button) (any, error) {
	g.must()
	var ans *tg.MessagesBotCallbackAnswer
	req := &tg.MessagesGetBotCallbackAnswerRequest{Peer: g.peer.Input, MsgID: msgID}
	req.SetData(data)
	err := a.do(ctx, func() (e error) { ans, e = a.cfg.RPC.MessagesGetBotCallbackAnswer(ctx, req); return })
	if err != nil {
		if tgerr.Is(err, "BOT_RESPONSE_TIMEOUT") {
			return map[string]any{"ok": true, "kind": "callback", "answered": false, "button": btn}, nil
		}
		return nil, err
	}
	out := map[string]any{"ok": true, "kind": "callback", "answered": true, "alert": ans.Alert, "button": btn}
	if msg, ok := ans.GetMessage(); ok {
		out["answer_text"] = msg
	}
	if u, ok := ans.GetURL(); ok {
		out["url"], out["opened"] = u, false
	}
	return out, nil
}

type pressIn struct {
	Peer      string `json:"peer"`
	MessageID int    `json:"message_id,omitempty" jsonschema:"message carrying the reply keyboard; default: the latest one in the chat"`
	Row       *int   `json:"row,omitempty"`
	Col       *int   `json:"col,omitempty"`
	Text      string `json:"text,omitempty"`
	SharePeer string `json:"share_peer,omitempty" jsonschema:"for request_peer buttons: the peer to share (must itself pass the write policy; 'me' shares your own account)"`
}

func toolPressReplyKeyboard(ctx context.Context, a *Agent, in pressIn) (any, error) {
	p, err := a.resolve(ctx, in.Peer)
	if err != nil {
		return nil, err
	}
	g, err := a.authorize(ctx, p, true)
	if err != nil {
		return nil, err
	}
	var m *tg.Message
	if in.MessageID > 0 {
		m, err = a.fetchMessage(ctx, p, in.MessageID)
		if err != nil {
			return nil, err
		}
	} else {
		_, raws, _, err := a.history(ctx, p, &tg.MessagesGetHistoryRequest{Limit: 50})
		if err != nil {
			return nil, err
		}
		for _, r := range raws {
			if _, ok := r.ReplyMarkup.(*tg.ReplyKeyboardMarkup); ok {
				m = r
				break
			}
		}
		if m == nil {
			return nil, toolerr.New(toolerr.NotFound, "no reply keyboard found in the last 50 messages")
		}
	}
	a.note(ctx, "", m.ID)
	cm, _ := a.R.convertMessage(m)
	if cm.Markup == nil || cm.Markup.Kind != "reply_keyboard" {
		return nil, toolerr.New(toolerr.NotFound, "message has no reply keyboard")
	}
	btn, err := FindButton(cm.Markup, in.Row, in.Col, in.Text)
	if err != nil {
		return nil, err
	}
	raw, _ := rawButton(m.ReplyMarkup, btn.Row, btn.Col)
	switch b := raw.(type) {
	case *tg.KeyboardButton:
		id, err := a.sendText(ctx, g, b.Text, nil, 0, 0)
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "message_id": id, "sent_text": b.Text, "button": btn}, nil
	case *tg.KeyboardButtonRequestPeer:
		return a.shareRequestedPeer(ctx, g, m.ID, b, in.SharePeer, btn)
	case *tg.KeyboardButtonRequestPhone:
		return nil, toolerr.New(toolerr.Unsupported, "request_phone would share the account's phone number; refused by design")
	case *tg.KeyboardButtonRequestGeoLocation:
		return nil, toolerr.New(toolerr.Unsupported, "request_geo would share a location; refused by design")
	case *tg.KeyboardButtonRequestPoll:
		return nil, toolerr.New(toolerr.Unsupported, "request_poll buttons are not supported")
	default:
		return nil, toolerr.New(toolerr.Unsupported, "button kind %q cannot be pressed", btn.Kind)
	}
}

func (a *Agent) shareRequestedPeer(ctx context.Context, g grant, msgID int, b *tg.KeyboardButtonRequestPeer, share string, btn Button) (any, error) {
	g.must()
	if share == "" {
		return nil, toolerr.New(toolerr.Unsupported,
			"this is a request_peer button: pass share_peer (a peer that passes the write policy, or 'me') to answer it")
	}
	sp, err := a.resolve(ctx, share)
	if err != nil {
		return nil, err
	}
	if _, err := a.authorize(ctx, sp, false); err != nil {
		return nil, err
	}
	a.note(ctx, g.peer.Label(), 0)
	req := &tg.MessagesSendBotRequestedPeerRequest{Peer: g.peer.Input, ButtonID: b.ButtonID,
		RequestedPeers: []tg.InputPeerClass{sp.Input}}
	req.SetMsgID(msgID)
	if err := a.do(ctx, func() (e error) { _, e = a.cfg.RPC.MessagesSendBotRequestedPeer(ctx, req); return }); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "shared": sp, "button": btn}, nil
}

// ---- mark_read ----

type markReadIn struct {
	Peer  string `json:"peer"`
	MaxID int    `json:"max_id,omitempty" jsonschema:"read up to this message id; default: everything"`
}

func toolMarkRead(ctx context.Context, a *Agent, in markReadIn) (any, error) {
	p, err := a.resolve(ctx, in.Peer)
	if err != nil {
		return nil, err
	}
	g, err := a.authorize(ctx, p, false)
	if err != nil {
		return nil, err
	}
	g.must()
	err = a.do(ctx, func() (e error) {
		if p.Channel != nil {
			_, e = a.cfg.RPC.ChannelsReadHistory(ctx, &tg.ChannelsReadHistoryRequest{Channel: p.Channel, MaxID: in.MaxID})
		} else {
			_, e = a.cfg.RPC.MessagesReadHistory(ctx, &tg.MessagesReadHistoryRequest{Peer: p.Input, MaxID: in.MaxID})
		}
		return
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "peer": p}, nil
}

// ---- join / leave ----

type joinIn struct {
	Target string `json:"target" jsonschema:"public @username / t.me/name, or a t.me/+hash invite link"`
}

func toolJoin(ctx context.Context, a *Agent, in joinIn) (any, error) {
	pr, err := ParseRef(in.Target)
	if err != nil {
		return nil, err
	}
	if pr.Invite != "" {
		g, err := a.authorizeInvite(ctx, pr.Invite)
		if err != nil {
			return nil, err
		}
		g.must()
		var res tg.MessagesChatInviteJoinResultClass
		if err := a.do(ctx, func() (e error) { res, e = a.cfg.RPC.MessagesImportChatInvite(ctx, pr.Invite); return }); err != nil {
			return nil, err
		}
		out := map[string]any{"ok": true}
		if _, ok := res.(*tg.MessagesChatInviteJoinResultWebView); ok {
			return nil, toolerr.New(toolerr.Unsupported, "Telegram asks for a web verification before joining; do it in an official app")
		}
		if j, ok := res.(*tg.MessagesChatInviteJoinResultOk); ok {
			if u, ok := j.Updates.(*tg.Updates); ok {
				a.R.Observe(u.Users, u.Chats)
				for _, c := range u.Chats {
					if ch, ok := c.(*tg.Channel); ok {
						out["peer"] = channelPeer(ch)
					}
				}
			}
		}
		return out, nil
	}
	p, err := a.resolve(ctx, in.Target)
	if err != nil {
		return nil, err
	}
	if p.Channel == nil {
		return nil, toolerr.New(toolerr.InvalidInput, "join works on public channels and supergroups only")
	}
	g, err := a.authorize(ctx, p, false)
	if err != nil {
		return nil, err
	}
	g.must()
	if err := a.do(ctx, func() (e error) { _, e = a.cfg.RPC.ChannelsJoinChannel(ctx, p.Channel); return }); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "peer": p}, nil
}

type leaveIn struct {
	Peer string `json:"peer" jsonschema:"a channel or group to leave"`
}

func toolLeave(ctx context.Context, a *Agent, in leaveIn) (any, error) {
	p, err := a.resolve(ctx, in.Peer)
	if err != nil {
		return nil, err
	}
	g, err := a.authorize(ctx, p, false)
	if err != nil {
		return nil, err
	}
	g.must()
	switch {
	case p.Channel != nil:
		err = a.do(ctx, func() (e error) { _, e = a.cfg.RPC.ChannelsLeaveChannel(ctx, p.Channel); return })
	case p.Kind == policy.KindChat:
		err = a.do(ctx, func() (e error) {
			_, e = a.cfg.RPC.MessagesDeleteChatUser(ctx, &tg.MessagesDeleteChatUserRequest{ChatID: p.rawID, UserID: &tg.InputUserSelf{}})
			return
		})
	default:
		return nil, toolerr.New(toolerr.InvalidInput, "only channels and groups can be left")
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "peer": p}, nil
}

// ---- ensure_topic ----

const maxTopicTitle = 128

type ensureTopicIn struct {
	Peer  string `json:"peer" jsonschema:"the forum group (supergroup with topics enabled)"`
	Title string `json:"title" jsonschema:"exact topic title, 1 to 128 characters"`
}

// topicError turns the RPC errors specific to forum topics into clear,
// actionable tool errors.
func topicError(err error) error {
	rpcErr, ok := tgerr.As(err)
	if !ok {
		return err
	}
	switch rpcErr.Type {
	case "CHANNEL_FORUM_MISSING":
		return toolerr.New(toolerr.Unsupported, "this group is not a forum: turn on Topics in the group settings")
	case "CHAT_ADMIN_REQUIRED", "CHAT_WRITE_FORBIDDEN", "CHAT_RESTRICTED":
		return toolerr.New(toolerr.Telegram, "the account lacks the admin right to manage topics in this group (%s)", rpcErr.Type)
	case "USER_NOT_PARTICIPANT", "CHANNEL_PRIVATE":
		return toolerr.New(toolerr.NotFound, "the account is not a member of this group (%s)", rpcErr.Type)
	case "TOPIC_TITLE_EMPTY":
		return toolerr.New(toolerr.InvalidInput, "topic title is empty")
	}
	return err
}

// findTopic pages through the forum's topics matching title and returns the id
// of the one whose title is exactly equal, or 0.
func (a *Agent) findTopic(ctx context.Context, p Peer, title string) (int, error) {
	req := &tg.MessagesGetForumTopicsRequest{Peer: p.Input, Limit: 100}
	req.SetQ(title)
	seen := 0
	for page := 0; page < 20; page++ {
		var res *tg.MessagesForumTopics
		if err := a.do(ctx, func() (e error) { res, e = a.cfg.RPC.MessagesGetForumTopics(ctx, req); return }); err != nil {
			return 0, topicError(err)
		}
		a.R.Observe(res.Users, res.Chats)
		if len(res.Topics) == 0 {
			return 0, nil
		}
		var last *tg.ForumTopic
		for _, tc := range res.Topics {
			t, ok := tc.(*tg.ForumTopic)
			if !ok {
				continue
			}
			last = t
			if t.Title == title {
				return t.ID, nil
			}
		}
		seen += len(res.Topics)
		if last == nil || seen >= res.Count {
			return 0, nil
		}
		// Offsets for the next page: date and id of the last topic's top message.
		next := &tg.MessagesGetForumTopicsRequest{Peer: p.Input, Limit: 100, OffsetTopic: last.ID, OffsetID: last.TopMessage}
		next.SetQ(title)
		for _, mc := range res.Messages {
			if m, ok := mc.(*tg.Message); ok && m.ID == last.TopMessage {
				next.OffsetDate = m.Date
			}
		}
		if next.OffsetDate == 0 {
			return 0, nil
		}
		req = next
	}
	return 0, nil
}

func toolEnsureTopic(ctx context.Context, a *Agent, in ensureTopicIn) (any, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" || utf8.RuneCountInString(title) > maxTopicTitle {
		return nil, toolerr.New(toolerr.InvalidInput, "title must be 1 to %d characters", maxTopicTitle)
	}
	p, err := a.resolve(ctx, in.Peer)
	if err != nil {
		return nil, err
	}
	if p.Channel == nil {
		return nil, toolerr.New(toolerr.InvalidInput, "ensure_topic works on forum groups (supergroups with topics) only")
	}
	g, err := a.authorize(ctx, p, false)
	if err != nil {
		return nil, err
	}
	g.must()
	id, err := a.findTopic(ctx, p, title)
	if err != nil {
		return nil, err
	}
	if id > 0 {
		a.note(ctx, "", id)
		return map[string]any{"ok": true, "topic_id": id, "created": false, "peer": p}, nil
	}
	rid := randomID()
	var upd tg.UpdatesClass
	err = a.do(ctx, func() (e error) {
		upd, e = a.cfg.RPC.MessagesCreateForumTopic(ctx, &tg.MessagesCreateForumTopicRequest{Peer: p.Input, Title: title, RandomID: rid})
		return
	})
	if err != nil {
		return nil, topicError(err)
	}
	id = a.sentID(upd, rid)
	if id == 0 {
		return nil, toolerr.New(toolerr.Telegram, "the topic was created but Telegram did not report its id; call ensure_topic again")
	}
	a.note(ctx, "", id)
	return map[string]any{"ok": true, "topic_id": id, "created": true, "peer": p}, nil
}
