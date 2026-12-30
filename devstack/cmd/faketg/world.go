package main

// A small Telegram: several bots, a history per chat, and a control API so a
// script can act as a user. It is faithful where a bot can be fooled:
//
//   - sendMessage/editMessageText check what Telegram checks that a bot
//     routinely gets wrong: HTML that does not parse, text over 4096
//     characters, callback_data over 64 bytes, "message is not modified",
//     editing or deleting a message that is not there.
//   - getUpdates is a real long poll with offset acknowledgement.
//   - a revoked token answers 401 on every method; a blocked user answers 403.
//
// Control API (loopback, tests only). <bot> is the username:
//
//	POST /_ctl/bots                    {username, token, id?, revoked?}  register / replace
//	POST /_ctl/{bot}/say               {user_id, text, first_name?}      the user sends text
//	POST /_ctl/{bot}/press             {user_id, label|data, message_id?} the user presses a button
//	POST /_ctl/{bot}/share             {user_id, request_id, users:[id]}  users_shared
//	POST /_ctl/{bot}/block             {user_id, blocked}                 the user (un)blocks the bot
//	GET  /_ctl/{bot}/chat/{user_id}    the whole history, oldest first
//	GET  /_ctl/{bot}/updates           how many updates are queued, not yet acknowledged
//	POST /_ctl/reset                   forget every chat (bots stay)

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type button struct {
	Text string `json:"text"`
	Data string `json:"data,omitempty"`
	URL  string `json:"url,omitempty"`
	// Copy is a copy_text button's value; Style is primary/success/danger.
	Copy  string `json:"copy,omitempty"`
	Style string `json:"style,omitempty"`
	// Request is set on a reply-keyboard request_users button.
	RequestUsers int64 `json:"request_users,omitempty"`
}

type message struct {
	ID       int64      `json:"id"`
	From     string     `json:"from"` // "bot" or "user"
	UserID   int64      `json:"user_id,omitempty"`
	Text     string     `json:"text"`
	Keyboard [][]button `json:"keyboard,omitempty"`
	Deleted  bool       `json:"deleted,omitempty"`
	Edited   bool       `json:"edited,omitempty"`
	Date     int64      `json:"date"`
}

type chat struct {
	next int64
	msgs []*message
}

type fbot struct {
	w        *world
	id       int64
	token    string
	username string
	revoked  bool
	blocked  map[int64]bool

	nextUpdate int64
	updates    []map[string]any
	wake       chan struct{}
	chats      map[int64]*chat
	answered   int
}

type world struct {
	mu     sync.Mutex
	byTok  map[string]*fbot
	byName map[string]*fbot
}

func newWorld() *world { return &world{byTok: map[string]*fbot{}, byName: map[string]*fbot{}} }

func (w *world) register(username, token string, id int64, revoked bool) (*fbot, error) {
	if username == "" || !strings.Contains(token, ":") {
		return nil, fmt.Errorf("a bot needs a username and a <digits>:<secret> token")
	}
	if id == 0 {
		id, _ = strconv.ParseInt(token[:strings.Index(token, ":")], 10, 64)
	}
	if id == 0 {
		return nil, fmt.Errorf("token must start with the numeric bot id")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if old := w.byName[username]; old != nil {
		delete(w.byTok, old.token)
	}
	b := &fbot{w: w, id: id, token: token, username: username, revoked: revoked, blocked: map[int64]bool{},
		nextUpdate: firstUpdateID(), wake: make(chan struct{}), chats: map[int64]*chat{}}
	w.byTok[token] = b
	w.byName[username] = b
	return b, nil
}

// loadEnv reads FAKETG_BOTS: comma separated username=token pairs.
func (w *world) loadEnv(v string) error {
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		u, t, ok := strings.Cut(p, "=")
		if !ok {
			return fmt.Errorf("FAKETG_BOTS: %q is not username=token", u)
		}
		if _, err := w.register(u, t, 0, false); err != nil {
			return fmt.Errorf("FAKETG_BOTS: %v", err)
		}
	}
	return nil
}

var tokenShape = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)

func (w *world) lazy(token string) *fbot {
	if !tokenShape.MatchString(token) {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if b := w.byTok[token]; b != nil {
		return b
	}
	id := int64(100000001)
	b := &fbot{w: w, id: id, token: token, username: "devstack_bot", blocked: map[int64]bool{},
		nextUpdate: firstUpdateID(), wake: make(chan struct{}), chats: map[int64]*chat{}}
	w.byTok[token] = b
	return b
}

func (w *world) bot(token string) *fbot {
	w.mu.Lock()
	b := w.byTok[token]
	w.mu.Unlock()
	if b != nil {
		return b
	}
	return w.lazy(token)
}

// ── Bot API ────────────────────────────────────────────────────────────────

func fail(rw http.ResponseWriter, code int, desc string) {
	rw.WriteHeader(code)
	_ = json.NewEncoder(rw).Encode(map[string]any{"ok": false, "error_code": code, "description": desc})
}

func ok(rw http.ResponseWriter, result any) {
	_ = json.NewEncoder(rw).Encode(map[string]any{"ok": true, "result": result})
}

// params reads a request body that is JSON or a form, plus the query.
func params(r *http.Request) map[string]any {
	out := map[string]any{}
	raw, _ := io.ReadAll(http.MaxBytesReader(nil, r.Body, 4<<20))
	if len(raw) > 0 {
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || raw[0] == '{' {
			_ = json.Unmarshal(raw, &out)
		} else if q, err := parseForm(string(raw)); err == nil {
			for k, v := range q {
				out[k] = v
			}
		}
	}
	for k, v := range r.URL.Query() {
		if _, has := out[k]; !has && len(v) > 0 {
			out[k] = v[0]
		}
	}
	return out
}

func parseForm(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, kv := range strings.Split(s, "&") {
		k, v, _ := strings.Cut(kv, "=")
		ks, err1 := urlDecode(k)
		vs, err2 := urlDecode(v)
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("bad form")
		}
		out[ks] = vs
	}
	return out, nil
}

func urlDecode(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '+':
			b.WriteByte(' ')
		case c == '%' && i+2 < len(s):
			n, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if err != nil {
				return "", err
			}
			b.WriteByte(byte(n))
			i += 2
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), nil
}

func num(v any) int64 {
	switch t := v.(type) {
	case int64:
		return t
	case float64:
		return int64(t)
	case string:
		n, _ := strconv.ParseInt(t, 10, 64)
		return n
	}
	return 0
}

func (w *world) api(rw http.ResponseWriter, r *http.Request, token, method string) {
	b := w.bot(token)
	if b == nil || b.revoked {
		fail(rw, 401, "Unauthorized")
		return
	}
	p := params(r)
	switch method {
	case "getMe":
		ok(rw, map[string]any{"id": b.id, "is_bot": true, "first_name": b.username, "username": b.username})
	case "getUpdates":
		b.getUpdates(rw, r, p)
	case "getChat":
		getChat(rw, p)
	case "sendMessage":
		b.send(rw, p)
	case "editMessageText":
		b.edit(rw, p, true)
	case "editMessageReplyMarkup":
		b.edit(rw, p, false)
	case "deleteMessage":
		b.del(rw, p)
	case "answerCallbackQuery":
		w.mu.Lock()
		b.answered++
		w.mu.Unlock()
		ok(rw, true)
	default:
		ok(rw, true)
	}
}

func (b *fbot) getUpdates(rw http.ResponseWriter, r *http.Request, p map[string]any) {
	offset := num(p["offset"])
	wait := time.Duration(num(p["timeout"])) * time.Second
	if wait > maxPoll {
		wait = maxPoll
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		b.w.mu.Lock()
		// An offset acknowledges everything before it.
		if offset > 0 {
			keep := b.updates[:0]
			for _, u := range b.updates {
				if num(u["update_id"]) >= offset {
					keep = append(keep, u)
				}
			}
			b.updates = keep
		}
		out := append([]map[string]any(nil), b.updates...)
		wake := b.wake
		b.w.mu.Unlock()
		if len(out) > 0 {
			ok(rw, out)
			return
		}
		select {
		case <-wake:
		case <-deadline.C:
			ok(rw, []any{})
			return
		case <-r.Context().Done():
			return
		}
	}
}

// push queues an update and wakes the poller. Call with w.mu held.
func (b *fbot) push(kind string, body map[string]any) {
	body["update_id"] = b.nextUpdate
	b.nextUpdate++
	_ = kind
	b.updates = append(b.updates, body)
	close(b.wake)
	b.wake = make(chan struct{})
}

func (b *fbot) chat(id int64) *chat {
	c := b.chats[id]
	if c == nil {
		c = &chat{}
		b.chats[id] = c
	}
	return c
}

func (c *chat) add(m *message) *message {
	c.next++
	m.ID = c.next
	m.Date = time.Now().Unix()
	c.msgs = append(c.msgs, m)
	return m
}

func (c *chat) find(id int64) *message {
	for _, m := range c.msgs {
		if m.ID == id && !m.Deleted {
			return m
		}
	}
	return nil
}

func (b *fbot) wire(m *message, chatID int64) map[string]any {
	out := map[string]any{"message_id": m.ID, "date": m.Date, "chat": map[string]any{"id": chatID, "type": "private"}, "text": m.Text}
	if m.From == "bot" {
		out["from"] = map[string]any{"id": b.id, "is_bot": true, "first_name": b.username, "username": b.username}
	} else {
		out["from"] = userObj(m.UserID, "")
	}
	return out
}

func userObj(id int64, name string) map[string]any {
	if name == "" {
		name = "User" + strconv.FormatInt(id, 10)
	}
	return map[string]any{"id": id, "is_bot": false, "first_name": name}
}

func keyboardOf(v any) ([][]button, string) {
	if v == nil {
		return nil, ""
	}
	if s, isStr := v.(string); isStr {
		var m any
		if json.Unmarshal([]byte(s), &m) != nil {
			return nil, "Bad Request: can't parse reply keyboard markup JSON object"
		}
		v = m
	}
	obj, _ := v.(map[string]any)
	rows, _ := obj["inline_keyboard"].([]any)
	isInline := rows != nil
	if !isInline {
		rows, _ = obj["keyboard"].([]any)
	}
	var out [][]button
	for _, r := range rows {
		var row []button
		cells, _ := r.([]any)
		for _, c := range cells {
			cm, _ := c.(map[string]any)
			bt := button{}
			bt.Text, _ = cm["text"].(string)
			bt.Data, _ = cm["callback_data"].(string)
			bt.URL, _ = cm["url"].(string)
			bt.Style, _ = cm["style"].(string)
			ct, hasCopy := cm["copy_text"].(map[string]any)
			if hasCopy {
				bt.Copy, _ = ct["text"].(string)
				if n := len([]rune(bt.Copy)); n < 1 || n > 256 {
					return nil, "Bad Request: can't parse inline keyboard button: copy text must be 1-256 characters"
				}
			}
			switch bt.Style {
			case "", "primary", "success", "danger":
			default:
				return nil, "Bad Request: can't parse inline keyboard button: unknown style"
			}
			if ru, has := cm["request_users"].(map[string]any); has {
				bt.RequestUsers = num(ru["request_id"])
			}
			if bt.Text == "" {
				return nil, "Bad Request: text buttons are unallowed in the inline keyboard"
			}
			if isInline {
				if len(bt.Data) > 64 {
					return nil, "Bad Request: BUTTON_DATA_INVALID"
				}
				if bt.Data == "" && bt.URL == "" && !hasCopy {
					return nil, "Bad Request: can't parse inline keyboard button: one of the optional fields must be used"
				}
				if bt.URL != "" && !strings.HasPrefix(bt.URL, "https://") && !strings.HasPrefix(bt.URL, "http://") && !strings.HasPrefix(bt.URL, "tg://") {
					return nil, "Bad Request: wrong HTTP URL specified"
				}
			}
			row = append(row, bt)
		}
		out = append(out, row)
	}
	return out, ""
}

func (b *fbot) send(rw http.ResponseWriter, p map[string]any) {
	chatID := num(p["chat_id"])
	text, _ := p["text"].(string)
	if chatID == 0 {
		fail(rw, 400, "Bad Request: chat_id is empty")
		return
	}
	if strings.TrimSpace(text) == "" {
		fail(rw, 400, "Bad Request: message text is empty")
		return
	}
	if e := checkText(text, p["parse_mode"]); e != "" {
		fail(rw, 400, e)
		return
	}
	kb, e := keyboardOf(p["reply_markup"])
	if e != "" {
		fail(rw, 400, e)
		return
	}
	b.w.mu.Lock()
	defer b.w.mu.Unlock()
	if b.blocked[chatID] {
		fail(rw, 403, "Forbidden: bot was blocked by the user")
		return
	}
	m := b.chat(chatID).add(&message{From: "bot", Text: text, Keyboard: kb})
	ok(rw, b.wire(m, chatID))
}

func (b *fbot) edit(rw http.ResponseWriter, p map[string]any, withText bool) {
	chatID, id := num(p["chat_id"]), num(p["message_id"])
	text, _ := p["text"].(string)
	if withText {
		if strings.TrimSpace(text) == "" {
			fail(rw, 400, "Bad Request: message text is empty")
			return
		}
		if e := checkText(text, p["parse_mode"]); e != "" {
			fail(rw, 400, e)
			return
		}
	}
	kb, e := keyboardOf(p["reply_markup"])
	if e != "" {
		fail(rw, 400, e)
		return
	}
	b.w.mu.Lock()
	defer b.w.mu.Unlock()
	m := b.chat(chatID).find(id)
	if m == nil || m.From != "bot" {
		fail(rw, 400, "Bad Request: message to edit not found")
		return
	}
	newText := m.Text
	if withText {
		newText = text
	}
	if newText == m.Text && sameKb(m.Keyboard, kb) {
		fail(rw, 400, "Bad Request: message is not modified: specified new message content and reply markup are exactly the same as a current content and reply markup of the message")
		return
	}
	m.Text, m.Keyboard, m.Edited = newText, kb, true
	ok(rw, b.wire(m, chatID))
}

func sameKb(a, b [][]button) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func (b *fbot) del(rw http.ResponseWriter, p map[string]any) {
	chatID, id := num(p["chat_id"]), num(p["message_id"])
	b.w.mu.Lock()
	defer b.w.mu.Unlock()
	// A bot may delete a user's message in a private chat too.
	m := b.chat(chatID).find(id)
	if m == nil {
		fail(rw, 400, "Bad Request: message to delete not found")
		return
	}
	m.Deleted = true
	ok(rw, true)
}

// ── HTML check ─────────────────────────────────────────────────────────────

var (
	allowedTags = map[string]bool{"b": true, "strong": true, "i": true, "em": true, "u": true, "ins": true, "s": true,
		"strike": true, "del": true, "a": true, "code": true, "pre": true, "tg-spoiler": true, "blockquote": true,
		"span": true, "tg-emoji": true}
	tagRe = regexp.MustCompile(`^<(/?)([A-Za-z][A-Za-z0-9-]*)(\s[^<>]*)?>`)
)

// checkText returns Telegram's error for text that would not be delivered.
func checkText(text string, parseMode any) string {
	if n := len([]rune(text)); n > 4096 {
		return "Bad Request: message is too long"
	}
	if pm, _ := parseMode.(string); !strings.EqualFold(pm, "HTML") {
		return ""
	}
	var stack []string
	for i := 0; i < len(text); i++ {
		if text[i] != '<' {
			continue
		}
		m := tagRe.FindStringSubmatch(text[i:])
		if m == nil {
			return "Bad Request: can't parse entities: Unsupported start tag \"" + snippet(text[i:]) + "\" at byte offset " + strconv.Itoa(i)
		}
		name := strings.ToLower(m[2])
		if !allowedTags[name] {
			return "Bad Request: can't parse entities: Unsupported start tag \"" + name + "\" at byte offset " + strconv.Itoa(i)
		}
		if m[1] == "/" {
			if len(stack) == 0 || stack[len(stack)-1] != name {
				return "Bad Request: can't parse entities: Unmatched end tag at byte offset " + strconv.Itoa(i) + ", expected \"</" + top(stack) + ">\", found \"</" + name + ">\""
			}
			stack = stack[:len(stack)-1]
		} else {
			stack = append(stack, name)
		}
		i += len(m[0]) - 1
	}
	if len(stack) > 0 {
		return "Bad Request: can't parse entities: Can't find end tag corresponding to start tag \"" + stack[len(stack)-1] + "\""
	}
	return ""
}

func top(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[len(s)-1]
}

func snippet(s string) string {
	if len(s) > 12 {
		s = s[:12]
	}
	if i := strings.IndexAny(s, " >\n"); i > 0 {
		s = s[:i]
	}
	return strings.TrimPrefix(s, "<")
}

// ── control API ────────────────────────────────────────────────────────────

func jsonIn(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(v)
}

func jsonOut(rw http.ResponseWriter, code int, v any) {
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(code)
	_ = json.NewEncoder(rw).Encode(v)
}

func (w *world) control(rw http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/_ctl/"), "/"), "/")
	switch {
	case len(parts) == 1 && parts[0] == "bots" && r.Method == http.MethodPost:
		var in struct {
			Username, Token string
			ID              int64
			Revoked         bool
		}
		if jsonIn(r, &in) != nil {
			jsonOut(rw, 400, map[string]string{"error": "bad json"})
			return
		}
		b, err := w.register(in.Username, in.Token, in.ID, in.Revoked)
		if err != nil {
			jsonOut(rw, 400, map[string]string{"error": err.Error()})
			return
		}
		jsonOut(rw, 200, map[string]any{"id": b.id, "username": b.username})
		return
	case len(parts) == 1 && parts[0] == "reset" && r.Method == http.MethodPost:
		w.mu.Lock()
		for _, b := range w.byName {
			b.chats, b.updates, b.blocked = map[int64]*chat{}, nil, map[int64]bool{}
		}
		w.mu.Unlock()
		jsonOut(rw, 200, map[string]bool{"ok": true})
		return
	case len(parts) < 2:
		http.NotFound(rw, r)
		return
	}
	w.mu.Lock()
	b := w.byName[parts[0]]
	w.mu.Unlock()
	if b == nil {
		jsonOut(rw, 404, map[string]string{"error": "no such bot " + parts[0]})
		return
	}
	switch {
	case parts[1] == "chat" && len(parts) == 3 && r.Method == http.MethodGet:
		uid, _ := strconv.ParseInt(parts[2], 10, 64)
		w.mu.Lock()
		msgs := append([]*message{}, b.chat(uid).msgs...)
		w.mu.Unlock()
		jsonOut(rw, 200, map[string]any{"messages": msgs})
	case parts[1] == "updates" && r.Method == http.MethodGet:
		w.mu.Lock()
		n := len(b.updates)
		w.mu.Unlock()
		jsonOut(rw, 200, map[string]int{"pending": n})
	case parts[1] == "say" && r.Method == http.MethodPost:
		var in struct {
			UserID    int64  `json:"user_id"`
			Text      string `json:"text"`
			FirstName string `json:"first_name"`
		}
		if jsonIn(r, &in) != nil || in.UserID == 0 || in.Text == "" {
			jsonOut(rw, 400, map[string]string{"error": "user_id and text are required"})
			return
		}
		w.mu.Lock()
		m := b.chat(in.UserID).add(&message{From: "user", UserID: in.UserID, Text: in.Text})
		msg := b.wire(m, in.UserID)
		msg["from"] = userObj(in.UserID, in.FirstName)
		if strings.HasPrefix(in.Text, "/") {
			n := len(in.Text)
			if i := strings.IndexAny(in.Text, " \n"); i > 0 {
				n = i
			}
			msg["entities"] = []map[string]any{{"type": "bot_command", "offset": 0, "length": n}}
		}
		b.push("message", map[string]any{"message": msg})
		w.mu.Unlock()
		jsonOut(rw, 200, map[string]int64{"message_id": m.ID})
	case parts[1] == "share" && r.Method == http.MethodPost:
		var in struct {
			UserID    int64   `json:"user_id"`
			RequestID int64   `json:"request_id"`
			Users     []int64 `json:"users"`
		}
		if jsonIn(r, &in) != nil || in.UserID == 0 || len(in.Users) == 0 {
			jsonOut(rw, 400, map[string]string{"error": "user_id and users are required"})
			return
		}
		w.mu.Lock()
		m := b.chat(in.UserID).add(&message{From: "user", UserID: in.UserID, Text: ""})
		msg := b.wire(m, in.UserID)
		delete(msg, "text")
		var us []map[string]any
		for _, u := range in.Users {
			us = append(us, map[string]any{"user_id": u})
		}
		msg["users_shared"] = map[string]any{"request_id": in.RequestID, "users": us}
		b.push("message", map[string]any{"message": msg})
		w.mu.Unlock()
		jsonOut(rw, 200, map[string]int64{"message_id": m.ID})
	case parts[1] == "block" && r.Method == http.MethodPost:
		var in struct {
			UserID  int64 `json:"user_id"`
			Blocked bool  `json:"blocked"`
		}
		if jsonIn(r, &in) != nil || in.UserID == 0 {
			jsonOut(rw, 400, map[string]string{"error": "user_id is required"})
			return
		}
		w.mu.Lock()
		b.blocked[in.UserID] = in.Blocked
		w.mu.Unlock()
		jsonOut(rw, 200, map[string]bool{"ok": true})
	case parts[1] == "press" && r.Method == http.MethodPost:
		var in struct {
			UserID    int64  `json:"user_id"`
			Label     string `json:"label"`
			Data      string `json:"data"`
			MessageID int64  `json:"message_id"`
			// ChatID is the chat the message is in when it is not the user's
			// own (another person pressing a button in someone else's chat).
			ChatID int64 `json:"chat_id"`
			// Force sends Data as the callback even if the message no longer
			// carries that button: a stale button, or a double click that
			// raced the edit.
			Force bool `json:"force"`
		}
		if jsonIn(r, &in) != nil || in.UserID == 0 || (in.Label == "" && in.Data == "") {
			jsonOut(rw, 400, map[string]string{"error": "user_id and label or data are required"})
			return
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		chatID := in.ChatID
		if chatID == 0 {
			chatID = in.UserID
		}
		c := b.chat(chatID)
		var target *message
		if in.MessageID != 0 {
			target = c.find(in.MessageID)
		} else {
			for i := len(c.msgs) - 1; i >= 0; i-- {
				if m := c.msgs[i]; m.From == "bot" && !m.Deleted && len(m.Keyboard) > 0 {
					target = m
					break
				}
			}
		}
		if target == nil {
			jsonOut(rw, 404, map[string]string{"error": "no such message with a keyboard"})
			return
		}
		var hit *button
		if in.Force {
			if in.Data == "" || in.MessageID == 0 {
				jsonOut(rw, 400, map[string]string{"error": "force needs data and message_id"})
				return
			}
			hit = &button{Text: "(forced)", Data: in.Data}
		}
		for ri := range target.Keyboard {
			for ci := range target.Keyboard[ri] {
				bt := &target.Keyboard[ri][ci]
				if (in.Label != "" && bt.Text == in.Label) || (in.Data != "" && bt.Data == in.Data) {
					hit = bt
				}
			}
		}
		if hit == nil || hit.Data == "" {
			jsonOut(rw, 404, map[string]string{"error": "no callback button like that on the message", "text": target.Text})
			return
		}
		msg := b.wire(target, chatID)
		b.push("callback_query", map[string]any{"callback_query": map[string]any{
			"id": strconv.FormatInt(time.Now().UnixNano(), 36), "from": userObj(in.UserID, ""),
			"message": msg, "chat_instance": "1", "data": hit.Data}})
		jsonOut(rw, 200, map[string]any{"message_id": target.ID, "data": hit.Data})
	default:
		http.NotFound(rw, r)
	}
}

// firstUpdateID starts update ids at the clock, so a restarted faketg never
// hands a bot ids below the offset it already acknowledged (Telegram's ids only
// grow).
func firstUpdateID() int64 { return time.Now().Unix() * 1000 }

// getChat resolves a public channel by @username or a channel by numeric id.
// A username starting with "nochan" does not exist (Telegram's "chat not
// found"); any other name is a channel whose id is derived from the name, so
// the same name always gives the same id.
func getChat(rw http.ResponseWriter, p map[string]any) {
	switch ref := p["chat_id"].(type) {
	case string:
		if name, isName := strings.CutPrefix(ref, "@"); isName {
			if name == "" || strings.HasPrefix(strings.ToLower(name), "nochan") {
				fail(rw, 400, "Bad Request: chat not found")
				return
			}
			var h int64
			for _, c := range strings.ToLower(name) {
				h = (h*131 + int64(c)) % 900_000_000
			}
			ok(rw, map[string]any{"id": -1_000_000_000_000 - h, "type": "channel", "title": "Channel " + name, "username": name})
			return
		}
		if n := num(ref); n != 0 {
			ok(rw, map[string]any{"id": n, "type": "channel", "title": "Channel"})
			return
		}
	case float64:
		ok(rw, map[string]any{"id": int64(ref), "type": "channel", "title": "Channel"})
		return
	}
	fail(rw, 400, "Bad Request: chat not found")
}
