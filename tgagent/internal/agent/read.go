package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/tg"

	"github.com/mrjvadi/tgagent/internal/toolerr"
)

const (
	maxLimit    = 100
	maxWaitSecs = 120
)

func clampLimit(n, def, max int) int {
	if n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

// resolve resolves a reference and notes the peer for the audit log.
func (a *Agent) resolve(ctx context.Context, ref string) (Peer, error) {
	var p Peer
	err := a.cfg.Guard.Do(ctx, func() error {
		var e error
		p, e = a.R.Resolve(ctx, ref)
		return e
	})
	if err != nil {
		return Peer{}, err
	}
	a.note(ctx, p.Label(), 0)
	return p, nil
}

func (a *Agent) do(ctx context.Context, fn func() error) error {
	return a.cfg.Guard.Do(ctx, fn)
}

// messageList observes entities and converts a messages response.
func (a *Agent) messageList(res tg.MessagesMessagesClass) ([]Message, []*tg.Message, int) {
	mod, ok := res.AsModified()
	if !ok {
		return nil, nil, 0
	}
	a.R.Observe(mod.GetUsers(), mod.GetChats())
	total := len(mod.GetMessages())
	switch v := res.(type) {
	case *tg.MessagesMessagesSlice:
		total = v.Count
	case *tg.MessagesChannelMessages:
		total = v.Count
	}
	var out []Message
	var raw []*tg.Message
	for _, mc := range mod.GetMessages() {
		if m, ok := a.R.convertMessage(mc); ok {
			out = append(out, m)
			if tm, ok := mc.(*tg.Message); ok {
				raw = append(raw, tm)
			}
		}
	}
	return out, raw, total
}

func (a *Agent) history(ctx context.Context, p Peer, req *tg.MessagesGetHistoryRequest) ([]Message, []*tg.Message, int, error) {
	req.Peer = p.Input
	var res tg.MessagesMessagesClass
	if err := a.do(ctx, func() (e error) { res, e = a.cfg.RPC.MessagesGetHistory(ctx, req); return }); err != nil {
		return nil, nil, 0, err
	}
	m, raw, total := a.messageList(res)
	return m, raw, total, nil
}

func peerMatches(m *tg.Message, p Peer) bool {
	switch v := m.PeerID.(type) {
	case *tg.PeerUser:
		return (p.Kind == "user" || p.Kind == "bot" || p.Kind == "saved") && v.UserID == p.rawID
	case *tg.PeerChat:
		return p.Kind == "chat" && v.ChatID == p.rawID
	case *tg.PeerChannel:
		return p.Kind == "channel" && v.ChannelID == p.rawID
	}
	return false
}

// fetchMessage gets one message and verifies it really belongs to p (ids of
// non-channel chats share one id space, so this check matters for policy).
func (a *Agent) fetchMessage(ctx context.Context, p Peer, id int) (*tg.Message, error) {
	if id <= 0 {
		return nil, toolerr.New(toolerr.InvalidInput, "message id must be positive")
	}
	var res tg.MessagesMessagesClass
	err := a.do(ctx, func() (e error) {
		if p.Channel != nil {
			res, e = a.cfg.RPC.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{Channel: p.Channel, ID: []tg.InputMessageClass{&tg.InputMessageID{ID: id}}})
		} else {
			res, e = a.cfg.RPC.MessagesGetMessages(ctx, []tg.InputMessageClass{&tg.InputMessageID{ID: id}})
		}
		return
	})
	if err != nil {
		return nil, err
	}
	_, raws, _ := a.messageList(res)
	for _, m := range raws {
		if m.ID == id && peerMatches(m, p) {
			return m, nil
		}
	}
	return nil, toolerr.New(toolerr.NotFound, "message %d not found in this chat", id)
}

// ---- get_me / resolve ----

type emptyIn struct{}

func toolGetMe(_ context.Context, a *Agent, _ emptyIn) (any, error) {
	return map[string]any{"me": a.cfg.Self}, nil
}

type resolveIn struct {
	Peer string `json:"peer" jsonschema:"@username, numeric id, t.me link (public or invite) or 'me'"`
}

func toolResolve(ctx context.Context, a *Agent, in resolveIn) (any, error) {
	pr, err := ParseRef(in.Peer)
	if err != nil {
		return nil, err
	}
	if pr.Invite != "" {
		var inv tg.ChatInviteClass
		if err := a.do(ctx, func() (e error) { inv, e = a.cfg.RPC.MessagesCheckChatInvite(ctx, pr.Invite); return }); err != nil {
			return nil, err
		}
		out := map[string]any{"invite": true}
		switch v := inv.(type) {
		case *tg.ChatInvite:
			out["title"], out["participants_count"] = v.Title, v.ParticipantsCount
			out["broadcast"], out["megagroup"] = v.Broadcast, v.Megagroup
			out["already_member"] = false
		case *tg.ChatInviteAlready:
			a.R.Observe(nil, []tg.ChatClass{v.Chat})
			out["already_member"] = true
		}
		return out, nil
	}
	p, err := a.resolve(ctx, in.Peer)
	if err != nil {
		return nil, err
	}
	return map[string]any{"peer": p}, nil
}

// ---- dialogs ----

type listDialogsIn struct {
	Limit      int    `json:"limit,omitempty" jsonschema:"page size, default 30, max 100"`
	Cursor     string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous page"`
	Archived   bool   `json:"archived,omitempty" jsonschema:"list the archive folder instead"`
	OnlyUnread bool   `json:"only_unread,omitempty" jsonschema:"keep only dialogs with unread messages"`
}

// DialogInfo is one row of list_dialogs.
type DialogInfo struct {
	Peer          *PeerBrief `json:"peer"`
	Unread        int        `json:"unread_count"`
	UnreadMention int        `json:"unread_mentions,omitempty"`
	MarkedUnread  bool       `json:"marked_unread,omitempty"`
	Pinned        bool       `json:"pinned,omitempty"`
	Last          *Message   `json:"last_message,omitempty"`
}

func (a *Agent) dialogsPage(ctx context.Context, limit int, cursor string, archived bool) ([]DialogInfo, string, error) {
	req := &tg.MessagesGetDialogsRequest{OffsetPeer: &tg.InputPeerEmpty{}, Limit: limit}
	if archived {
		req.SetFolderID(1)
	}
	if cursor != "" {
		parts := strings.Split(cursor, ":")
		if len(parts) != 3 {
			return nil, "", toolerr.New(toolerr.InvalidInput, "bad cursor")
		}
		d, e1 := strconv.Atoi(parts[0])
		id, e2 := strconv.Atoi(parts[1])
		pid, e3 := strconv.ParseInt(parts[2], 10, 64)
		if e1 != nil || e2 != nil || e3 != nil {
			return nil, "", toolerr.New(toolerr.InvalidInput, "bad cursor")
		}
		req.OffsetDate, req.OffsetID = d, id
		if p, ok := a.R.lookupID(pid); ok {
			req.OffsetPeer = p.Input
		}
	}
	var res tg.MessagesDialogsClass
	if err := a.do(ctx, func() (e error) { res, e = a.cfg.RPC.MessagesGetDialogs(ctx, req); return }); err != nil {
		return nil, "", err
	}
	mod, ok := res.AsModified()
	if !ok {
		return nil, "", nil
	}
	a.R.Observe(mod.GetUsers(), mod.GetChats())
	last := map[string]Message{}
	var lastRaw *tg.Message
	for _, mc := range mod.GetMessages() {
		if m, ok := a.R.convertMessage(mc); ok {
			if m.Chat != nil {
				last[itoa(m.Chat.ID)+"/"+itoa(int64(m.ID))] = m
			}
		}
		if tm, ok := mc.(*tg.Message); ok {
			lastRaw = tm
		}
	}
	var out []DialogInfo
	var lastDialog *tg.Dialog
	for _, dc := range mod.GetDialogs() {
		d, ok := dc.(*tg.Dialog)
		if !ok {
			continue
		}
		lastDialog = d
		info := DialogInfo{Peer: a.R.brief(d.Peer), Unread: d.UnreadCount, UnreadMention: d.UnreadMentionsCount,
			MarkedUnread: d.UnreadMark, Pinned: d.Pinned}
		if info.Peer != nil {
			if m, ok := last[itoa(info.Peer.ID)+"/"+itoa(int64(d.TopMessage))]; ok {
				if len(m.Text) > 200 {
					m.Text = truncateUTF8(m.Text, 200) + "..."
				}
				m.Chat = nil
				info.Last = &m
			}
		}
		out = append(out, info)
	}
	next := ""
	_, isSlice := res.(*tg.MessagesDialogsSlice)
	if isSlice && lastDialog != nil && lastRaw != nil && len(out) >= limit {
		if pb := a.R.brief(lastDialog.Peer); pb != nil {
			if lm, ok := last[itoa(pb.ID)+"/"+itoa(int64(lastDialog.TopMessage))]; ok {
				next = fmt.Sprintf("%d:%d:%d", unixOf(lm.Date), lm.ID, pb.ID)
			}
		}
	}
	return out, next, nil
}

func unixOf(rfc string) int {
	t, err := time.Parse(time.RFC3339, rfc)
	if err != nil {
		return 0
	}
	return int(t.Unix())
}

func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func toolListDialogs(ctx context.Context, a *Agent, in listDialogsIn) (any, error) {
	limit := clampLimit(in.Limit, 30, maxLimit)
	rows, next, err := a.dialogsPage(ctx, limit, in.Cursor, in.Archived)
	if err != nil {
		return nil, err
	}
	if in.OnlyUnread {
		rows = filterUnread(rows)
	}
	return map[string]any{"dialogs": rows, "next_cursor": next}, nil
}

func filterUnread(rows []DialogInfo) []DialogInfo {
	var out []DialogInfo
	for _, r := range rows {
		if r.Unread > 0 || r.MarkedUnread {
			out = append(out, r)
		}
	}
	return out
}

type unreadIn struct {
	Limit int `json:"limit,omitempty" jsonschema:"max dialogs returned, default 30, max 100"`
}

func toolUnread(ctx context.Context, a *Agent, in unreadIn) (any, error) {
	limit := clampLimit(in.Limit, 30, maxLimit)
	var out []DialogInfo
	cursor := ""
	for page := 0; page < 5 && len(out) < limit; page++ {
		rows, next, err := a.dialogsPage(ctx, 100, cursor, false)
		if err != nil {
			return nil, err
		}
		out = append(out, filterUnread(rows)...)
		if next == "" {
			break
		}
		cursor = next
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{"dialogs": out}, nil
}

// ---- messages ----

type readMessagesIn struct {
	Peer     string `json:"peer"`
	Limit    int    `json:"limit,omitempty" jsonschema:"default 20, max 100"`
	OffsetID int    `json:"offset_id,omitempty" jsonschema:"return messages older than this id (paging)"`
	MinID    int    `json:"min_id,omitempty" jsonschema:"return only messages newer than this id"`
}

func toolReadMessages(ctx context.Context, a *Agent, in readMessagesIn) (any, error) {
	p, err := a.resolve(ctx, in.Peer)
	if err != nil {
		return nil, err
	}
	msgs, _, total, err := a.history(ctx, p, &tg.MessagesGetHistoryRequest{
		Limit: clampLimit(in.Limit, 20, maxLimit), OffsetID: in.OffsetID, MinID: in.MinID})
	if err != nil {
		return nil, err
	}
	return map[string]any{"peer": p, "messages": msgs, "total": total}, nil
}

type getMessageIn struct {
	Peer string `json:"peer"`
	ID   int    `json:"id" jsonschema:"message id"`
}

func toolGetMessage(ctx context.Context, a *Agent, in getMessageIn) (any, error) {
	p, err := a.resolve(ctx, in.Peer)
	if err != nil {
		return nil, err
	}
	m, err := a.fetchMessage(ctx, p, in.ID)
	if err != nil {
		return nil, err
	}
	a.note(ctx, "", in.ID)
	cm, _ := a.R.convertMessage(m)
	return map[string]any{"message": cm}, nil
}

type searchMessagesIn struct {
	Peer     string `json:"peer"`
	Query    string `json:"query"`
	Limit    int    `json:"limit,omitempty" jsonschema:"default 20, max 100"`
	OffsetID int    `json:"offset_id,omitempty" jsonschema:"return results older than this id (paging)"`
}

func toolSearchMessages(ctx context.Context, a *Agent, in searchMessagesIn) (any, error) {
	if strings.TrimSpace(in.Query) == "" {
		return nil, toolerr.New(toolerr.InvalidInput, "query is empty")
	}
	p, err := a.resolve(ctx, in.Peer)
	if err != nil {
		return nil, err
	}
	var res tg.MessagesMessagesClass
	err = a.do(ctx, func() (e error) {
		res, e = a.cfg.RPC.MessagesSearch(ctx, &tg.MessagesSearchRequest{Peer: p.Input, Q: in.Query,
			Filter: &tg.InputMessagesFilterEmpty{}, Limit: clampLimit(in.Limit, 20, maxLimit), OffsetID: in.OffsetID})
		return
	})
	if err != nil {
		return nil, err
	}
	msgs, _, total := a.messageList(res)
	return map[string]any{"peer": p, "messages": msgs, "total": total}, nil
}

type searchGlobalIn struct {
	Query string `json:"query"`
	Limit int    `json:"limit,omitempty" jsonschema:"default 20, max 50"`
}

func toolSearchGlobal(ctx context.Context, a *Agent, in searchGlobalIn) (any, error) {
	if strings.TrimSpace(in.Query) == "" {
		return nil, toolerr.New(toolerr.InvalidInput, "query is empty")
	}
	var res tg.MessagesMessagesClass
	err := a.do(ctx, func() (e error) {
		res, e = a.cfg.RPC.MessagesSearchGlobal(ctx, &tg.MessagesSearchGlobalRequest{Q: in.Query,
			Filter: &tg.InputMessagesFilterEmpty{}, OffsetPeer: &tg.InputPeerEmpty{}, Limit: clampLimit(in.Limit, 20, 50)})
		return
	})
	if err != nil {
		return nil, err
	}
	msgs, _, total := a.messageList(res)
	return map[string]any{"messages": msgs, "total": total}, nil
}

// ---- wait_for_message ----

type waitIn struct {
	Peer           string `json:"peer"`
	AfterID        int    `json:"after_id,omitempty" jsonschema:"only react to messages newer than this id; default: the latest id at call time"`
	Contains       string `json:"contains,omitempty" jsonschema:"case-insensitive text the message must contain"`
	Regex          string `json:"regex,omitempty" jsonschema:"regular expression the text must match"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"default 30, max 120"`
}

func toolWaitForMessage(ctx context.Context, a *Agent, in waitIn) (any, error) {
	var re *regexp.Regexp
	if in.Regex != "" {
		var err error
		if re, err = regexp.Compile(in.Regex); err != nil {
			return nil, toolerr.New(toolerr.InvalidInput, "regex does not compile")
		}
	}
	timeout := time.Duration(clampLimit(in.TimeoutSeconds, 30, maxWaitSecs)) * time.Second
	p, err := a.resolve(ctx, in.Peer)
	if err != nil {
		return nil, err
	}
	match := func(m Message) bool {
		if in.Contains != "" && !strings.Contains(strings.ToLower(m.Text), strings.ToLower(in.Contains)) {
			return false
		}
		return re == nil || re.MatchString(m.Text)
	}
	deadline := time.Now().Add(timeout)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	after := in.AfterID
	seen := map[int]int{} // id -> edit date
	first := true
	for {
		msgs, _, _, err := a.history(ctx, p, &tg.MessagesGetHistoryRequest{Limit: 20})
		if err != nil {
			if ctx.Err() != nil {
				return map[string]any{"timed_out": true, "after_id": after}, nil
			}
			return nil, err
		}
		if first && after == 0 {
			for _, m := range msgs {
				if m.ID > after {
					after = m.ID
				}
			}
		}
		// oldest first
		for i := len(msgs) - 1; i >= 0; i-- {
			m := msgs[i]
			if m.Out {
				continue
			}
			prev, known := seen[m.ID]
			seen[m.ID] = m.editUnix
			if first && m.ID <= after {
				continue // baseline
			}
			event := ""
			switch {
			case !known && m.ID > after:
				event = "new"
			case known && m.editUnix != prev:
				event = "edit"
			}
			if event != "" && match(m) {
				a.note(ctx, "", m.ID)
				return map[string]any{"event": event, "message": m, "after_id": after}, nil
			}
		}
		first = false
		wait := a.cfg.PollInterval + a.cfg.Guard.Jitter(a.cfg.PollInterval/4)
		if err := a.cfg.Guard.Sleep(ctx, wait); err != nil {
			return map[string]any{"timed_out": true, "after_id": after}, nil
		}
	}
}

// ---- download_media ----

type downloadIn struct {
	Peer      string `json:"peer"`
	MessageID int    `json:"message_id"`
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]`)

type capWriter struct {
	f    *os.File
	left int64
}

func (w *capWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.left {
		return 0, toolerr.New(toolerr.InvalidInput, "media exceeds the size cap")
	}
	w.left -= int64(len(p))
	return w.f.Write(p)
}

func toolDownloadMedia(ctx context.Context, a *Agent, in downloadIn) (any, error) {
	p, err := a.resolve(ctx, in.Peer)
	if err != nil {
		return nil, err
	}
	m, err := a.fetchMessage(ctx, p, in.MessageID)
	if err != nil {
		return nil, err
	}
	a.note(ctx, "", in.MessageID)
	var loc tg.InputFileLocationClass
	var size int64
	name := fmt.Sprintf("%d_%d", p.rawID, m.ID)
	switch md := m.Media.(type) {
	case *tg.MessageMediaPhoto:
		ph, ok := md.Photo.(*tg.Photo)
		if !ok {
			return nil, toolerr.New(toolerr.NotFound, "photo is not available")
		}
		best, bsz := "", 0
		for _, sc := range ph.Sizes {
			switch s := sc.(type) {
			case *tg.PhotoSize:
				if s.Size >= bsz {
					best, bsz = s.Type, s.Size
				}
			case *tg.PhotoSizeProgressive:
				if n := len(s.Sizes); n > 0 && s.Sizes[n-1] >= bsz {
					best, bsz = s.Type, s.Sizes[n-1]
				}
			}
		}
		if best == "" {
			return nil, toolerr.New(toolerr.NotFound, "no downloadable photo size")
		}
		loc = &tg.InputPhotoFileLocation{ID: ph.ID, AccessHash: ph.AccessHash, FileReference: ph.FileReference, ThumbSize: best}
		size = int64(bsz)
		name += ".jpg"
	case *tg.MessageMediaDocument:
		d, ok := md.Document.(*tg.Document)
		if !ok {
			return nil, toolerr.New(toolerr.NotFound, "document is not available")
		}
		loc = &tg.InputDocumentFileLocation{ID: d.ID, AccessHash: d.AccessHash, FileReference: d.FileReference}
		size = d.Size
		for _, at := range d.Attributes {
			if f, ok := at.(*tg.DocumentAttributeFilename); ok {
				name += "_" + filepath.Base(f.FileName)
			}
		}
	default:
		return nil, toolerr.New(toolerr.NotFound, "message has no downloadable media")
	}
	if size > a.cfg.MaxDownload {
		return nil, toolerr.New(toolerr.InvalidInput, "media is %d bytes, over the %d byte cap", size, a.cfg.MaxDownload)
	}
	name = unsafeName.ReplaceAllString(name, "_")
	if len(name) > 120 {
		name = name[len(name)-120:]
	}
	dir := a.cfg.Home.Path("downloads")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, toolerr.New(toolerr.Internal, "cannot create downloads directory")
	}
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, toolerr.New(toolerr.Internal, "cannot create download file")
	}
	defer f.Close()
	cw := &capWriter{f: f, left: a.cfg.MaxDownload}
	err = a.do(ctx, func() error {
		if _, e := f.Seek(0, 0); e != nil {
			return e
		}
		if e := f.Truncate(0); e != nil {
			return e
		}
		cw.left = a.cfg.MaxDownload
		_, e := downloader.NewDownloader().Download(a.cfg.RPC, loc).Stream(ctx, cw)
		return e
	})
	if err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	st, _ := f.Stat()
	return map[string]any{"path": path, "size": st.Size(), "media": summarizeMedia(m.Media)}, nil
}

// ---- channel_info ----

type channelInfoIn struct {
	Peer string `json:"peer" jsonschema:"a channel or group"`
}

func toolChannelInfo(ctx context.Context, a *Agent, in channelInfoIn) (any, error) {
	p, err := a.resolve(ctx, in.Peer)
	if err != nil {
		return nil, err
	}
	var full *tg.MessagesChatFull
	switch {
	case p.Channel != nil:
		err = a.do(ctx, func() (e error) { full, e = a.cfg.RPC.ChannelsGetFullChannel(ctx, p.Channel); return })
	case p.Kind == "chat":
		err = a.do(ctx, func() (e error) { full, e = a.cfg.RPC.MessagesGetFullChat(ctx, p.rawID); return })
	default:
		return nil, toolerr.New(toolerr.InvalidInput, "channel_info works on channels and groups; use resolve for users")
	}
	if err != nil {
		return nil, err
	}
	a.R.Observe(full.Users, full.Chats)
	out := map[string]any{"peer": p}
	switch f := full.FullChat.(type) {
	case *tg.ChannelFull:
		out["about"] = f.About
		if n, ok := f.GetParticipantsCount(); ok {
			out["participants_count"] = n
		}
		if n, ok := f.GetAdminsCount(); ok {
			out["admins_count"] = n
		}
		if n, ok := f.GetLinkedChatID(); ok {
			out["linked_chat_id"] = -1000000000000 - n
		}
		out["slowmode_seconds"] = f.SlowmodeSeconds
	case *tg.ChatFull:
		out["about"] = f.About
		if pt, ok := f.Participants.(*tg.ChatParticipants); ok {
			out["participants_count"] = len(pt.Participants)
		}
	}
	for _, c := range full.Chats {
		if ch, ok := c.(*tg.Channel); ok && ch.ID == p.rawID {
			out["broadcast"], out["megagroup"], out["verified"] = ch.Broadcast, ch.Megagroup, ch.Verified
		}
	}
	return out, nil
}
