package main

// A user at a Telegram client, driven through faketg's control API.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type button struct {
	Text string `json:"text"`
	Data string `json:"data"`
	URL  string `json:"url"`
}

type msg struct {
	ID       int64      `json:"id"`
	From     string     `json:"from"`
	Text     string     `json:"text"`
	Keyboard [][]button `json:"keyboard"`
	Deleted  bool       `json:"deleted"`
	Edited   bool       `json:"edited"`
}

type tgc struct{ base string }

var htmlTag = regexp.MustCompile(`<[^>]+>`)

// plain is what a person reads: no tags, no zero-width joiners, one space.
func plain(s string) string {
	s = htmlTag.ReplaceAllString(s, "")
	s = strings.NewReplacer("‌", "", "&lt;", "<", "&gt;", ">", "&amp;", "&", "&quot;", `"`).Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

func (m msg) Plain() string { return plain(m.Text) }

func (m msg) hasButton(contains string) (button, bool) {
	want := plain(contains)
	for _, row := range m.Keyboard {
		for _, b := range row {
			if strings.Contains(plain(b.Text), want) {
				return b, true
			}
		}
	}
	return button{}, false
}

func (t tgc) post(path string, body any) (int, []byte, error) {
	raw, _ := json.Marshal(body)
	resp, err := http.Post(t.base+path, "application/json", bytes.NewReader(raw))
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out, nil
}

func (t tgc) register(username, token string, revoked bool) error {
	code, out, err := t.post("/_ctl/bots", map[string]any{"username": username, "token": token, "revoked": revoked})
	if err != nil || code != 200 {
		return fmt.Errorf("register %s: %d %s %v", username, code, out, err)
	}
	return nil
}

func (t tgc) history(bot string, user int64) ([]msg, error) {
	resp, err := http.Get(fmt.Sprintf("%s/_ctl/%s/chat/%d", t.base, bot, user))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out struct{ Messages []msg }
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out.Messages, nil
}

// live is the bot's messages the user can still see.
func live(h []msg) []msg {
	var out []msg
	for _, m := range h {
		if m.From == "bot" && !m.Deleted {
			out = append(out, m)
		}
	}
	return out
}

func lastBot(h []msg) (msg, bool) {
	l := live(h)
	if len(l) == 0 {
		return msg{}, false
	}
	return l[len(l)-1], true
}

func (t tgc) say(bot string, user int64, text string) error {
	code, out, err := t.post("/_ctl/"+bot+"/say", map[string]any{"user_id": user, "text": text})
	if err != nil || code != 200 {
		return fmt.Errorf("say: %d %s %v", code, out, err)
	}
	return nil
}

func (t tgc) share(bot string, user int64, requestID int64, who int64) error {
	code, out, err := t.post("/_ctl/"+bot+"/share", map[string]any{"user_id": user, "request_id": requestID, "users": []int64{who}})
	if err != nil || code != 200 {
		return fmt.Errorf("share: %d %s %v", code, out, err)
	}
	return nil
}

func (t tgc) block(bot string, user int64, blocked bool) error {
	_, _, err := t.post("/_ctl/"+bot+"/block", map[string]any{"user_id": user, "blocked": blocked})
	return err
}

// pressOpts: chat is the chat the message is in (0 = the user's own).
func (t tgc) pressRaw(bot string, user, chat int64, msgID int64, data string, force bool) error {
	code, out, err := t.post("/_ctl/"+bot+"/press", map[string]any{"user_id": user, "chat_id": chat, "message_id": msgID, "data": data, "force": force})
	if err != nil || code != 200 {
		return fmt.Errorf("press: %d %s %v", code, out, err)
	}
	return nil
}

// await polls the chat until pred holds, or fails with the transcript.
func (t tgc) await(bot string, user int64, what string, pred func(h []msg) bool) ([]msg, error) {
	return t.awaitFor(20*time.Second, bot, user, what, pred)
}

func (t tgc) awaitFor(limit time.Duration, bot string, user int64, what string, pred func(h []msg) bool) ([]msg, error) {
	var h []msg
	end := time.Now().Add(limit)
	for {
		var err error
		if h, err = t.history(bot, user); err != nil {
			return nil, err
		}
		if pred(h) {
			return h, nil
		}
		if time.Now().After(end) {
			return h, fmt.Errorf("timed out waiting for %s\n%s", what, transcript(bot, user, h))
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func transcript(bot string, user int64, h []msg) string {
	var b strings.Builder
	fmt.Fprintf(&b, "  --- %s with user %d ---\n", bot, user)
	for _, m := range h {
		who, del := "BOT ", ""
		if m.From == "user" {
			who = "USER"
		}
		if m.Deleted {
			del = " [deleted]"
		}
		fmt.Fprintf(&b, "  %s #%d%s %s\n", who, m.ID, del, m.Plain())
		for _, row := range m.Keyboard {
			var l []string
			for _, bt := range row {
				l = append(l, "["+plain(bt.Text)+"]")
			}
			fmt.Fprintf(&b, "         %s\n", strings.Join(l, " "))
		}
	}
	return b.String()
}

// sig fingerprints what the user sees, so "the bot answered" is "it changed".
func sig(h []msg) string {
	var b strings.Builder
	for _, m := range h {
		fmt.Fprintf(&b, "%d|%s|%v|%d;", m.ID, m.Text, m.Deleted, len(m.Keyboard))
	}
	return b.String()
}

// act does something as the user and waits for the bot to answer: ok is
// judged on the messages that are new or were edited since the action began,
// so a screen that was already there cannot satisfy it. An action that gets no
// answer fails with the transcript.
func (t tgc) act(bot string, user int64, what string, do func() error, ok func(h []msg) bool) ([]msg, error) {
	before, err := t.history(bot, user)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, m := range before {
		seen[fmt.Sprintf("%d|%s|%v", m.ID, m.Text, m.Deleted)] = true
	}
	if err := do(); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	h, err := t.await(bot, user, what, func(h []msg) bool {
		return ok(fresh(h, seen))
	})
	if err != nil {
		return h, fmt.Errorf("%s: %w", what, err)
	}
	time.Sleep(550 * time.Millisecond) // the bots' limiter lets about two actions a second through, like a person typing
	return fresh(h, seen), nil
}

// fresh keeps what was not on screen before: new messages and edited ones.
func fresh(h []msg, seen map[string]bool) []msg {
	var out []msg
	for _, m := range h {
		if m.From == "user" || !seen[fmt.Sprintf("%d|%s|%v", m.ID, m.Text, m.Deleted)] {
			out = append(out, m)
		}
	}
	return out
}

func (t tgc) sayAnd(bot string, user int64, text string, ok func(h []msg) bool) ([]msg, error) {
	return t.act(bot, user, fmt.Sprintf("%d says %q to %s", user, shorten(text), bot), func() error { return t.say(bot, user, text) }, ok)
}

// pressAnd presses the button whose label contains label on the newest bot
// message that has one.
func (t tgc) pressAnd(bot string, user int64, label string, ok func(h []msg) bool) ([]msg, error) {
	return t.act(bot, user, fmt.Sprintf("%d presses «%s» on %s", user, label, bot), func() error {
		h, err := t.history(bot, user)
		if err != nil {
			return err
		}
		l := live(h)
		for i := len(l) - 1; i >= 0; i-- {
			if b, found := l[i].hasButton(label); found && b.Data != "" {
				return t.pressRaw(bot, user, 0, l[i].ID, b.Data, false)
			}
		}
		return fmt.Errorf("no button «%s»\n%s", label, transcript(bot, user, h))
	}, ok)
}

func shorten(s string) string {
	if r := []rune(s); len(r) > 40 {
		return string(r[:40]) + "…"
	}
	return s
}

// has is a predicate: the newest visible bot message contains every needle.
func has(needles ...string) func([]msg) bool {
	return func(h []msg) bool {
		m, ok := lastBot(h)
		if !ok {
			return false
		}
		for _, n := range needles {
			if !strings.Contains(m.Plain(), plain(n)) {
				return false
			}
		}
		return true
	}
}

// anyHas: some visible bot message contains every needle.
func anyHas(needles ...string) func([]msg) bool {
	return func(h []msg) bool {
		for _, m := range live(h) {
			all := true
			for _, n := range needles {
				if !strings.Contains(m.Plain(), plain(n)) {
					all = false
				}
			}
			if all {
				return true
			}
		}
		return false
	}
}

func count(h []msg, needles ...string) int {
	n := 0
	for _, m := range live(h) {
		all := true
		for _, x := range needles {
			if !strings.Contains(m.Plain(), plain(x)) {
				all = false
			}
		}
		if all {
			n++
		}
	}
	return n
}
