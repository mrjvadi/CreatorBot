package bot

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
)

type call struct {
	method string
	p      map[string]any
}

func (c call) text() string {
	if s, ok := c.p["text"].(string); ok {
		return s
	}
	rich, _ := c.p["rich_message"].(map[string]any)
	s, _ := rich["html"].(string)
	return s
}

type telegram struct {
	mu      sync.Mutex
	calls   []call
	refuse  map[string]int // method -> error code
	file    string
	member  string // what getChatMember says of anyone
	message int64
	// closed are chats that may not be written to, gone messages that cannot be
	// replied to.
	closed map[string]bool
	gone   map[string]bool
}

func (t *telegram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/file/") {
		_, _ = io.WriteString(w, t.file)
		return
	}
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	c := call{method: method, p: map[string]any{}}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		_ = r.ParseMultipartForm(1 << 20)
		c.p["chat_id"] = r.FormValue("chat_id")
	} else {
		d := json.NewDecoder(r.Body)
		d.UseNumber()
		_ = d.Decode(&c.p)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.calls = append(t.calls, c)
	if code := t.refuse[method]; code != 0 {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": code, "description": "no"})
		return
	}
	reply, _ := c.p["reply_parameters"].(map[string]any)
	switch {
	case t.closed[fmt.Sprint(c.p["chat_id"])]:
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 403, "description": "bot was blocked"})
		return
	case reply != nil && t.gone[fmt.Sprint(reply["message_id"])]:
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": "message to be replied not found"})
		return
	}
	var result any = true
	switch method {
	case "sendMessage", "sendPhoto", "sendRichMessage":
		t.message++
		result = map[string]any{"message_id": t.message}
	case "sendDocument":
		t.message++
		result = map[string]any{"message_id": t.message, "document": map[string]any{"file_id": "DOC1"}}
	case "getMe":
		result = map[string]any{"id": 99, "username": "NilAgent", "is_bot": true}
	case "getFile":
		result = map[string]any{"file_path": "doc/a.csv", "file_size": len(t.file)}
	case "getMyDescription", "getMyShortDescription":
		result = map[string]any{}
	case "getChatMember":
		result = map[string]any{"status": t.member}
	case "getUpdates":
		result = []any{}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func (t *telegram) of(method string) []call {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []call
	for _, c := range t.calls {
		if c.method == method {
			out = append(out, c)
		}
	}
	return out
}

// said is every text sent or written into a message, in order.
func (t *telegram) said() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var s []string
	for _, c := range t.calls {
		if c.method == "sendMessage" || c.method == "sendRichMessage" || c.method == "editMessageText" {
			s = append(s, c.text())
		}
	}
	return strings.Join(s, "\n---\n")
}

func (t *telegram) reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.calls = nil
}

// reply is what the fake model answers to one request.
type reply struct {
	status int
	text   string
	tool   string
	args   string
	wait   <-chan struct{}
}

type model struct {
	mu     sync.Mutex
	bodies []string
	queue  []reply
	// tasks answers the side calls ("[task:name]") by name; side records them.
	tasks map[string]string
	side  []string
	// metered reports the estimated size of each request as its prompt tokens.
	metered bool
	// teach answers the learning calls by the message they hold.
	teach func(message string) string
}

var taskRE = regexp.MustCompile(`\[task:([a-z]+)\]`)

func (m *model) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	if task := taskRE.FindSubmatch(b); task != nil {
		m.mu.Lock()
		m.side = append(m.side, string(b))
		out := m.tasks[string(task[1])]
		if string(task[1]) == "learn" && m.teach != nil {
			out = m.teach(taught(b))
		}
		m.mu.Unlock()
		if out == "" {
			out = "{}"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": out}}}})
		return
	}
	m.mu.Lock()
	m.bodies = append(m.bodies, string(b))
	prompt := 7
	if m.metered {
		prompt = tokens(string(b))
	}
	next := reply{text: "پاسخ ۱۲۳"}
	if len(m.queue) > 0 {
		next, m.queue = m.queue[0], m.queue[1:]
	}
	// A real model that is offered no tools answers in words.
	for m.metered && next.tool != "" && !strings.Contains(string(b), `"tools":`) && len(m.queue) > 0 {
		next, m.queue = m.queue[0], m.queue[1:]
	}
	m.mu.Unlock()
	if next.wait != nil {
		select {
		case <-next.wait:
		case <-r.Context().Done():
			return
		}
	}
	if next.status != 0 {
		w.WriteHeader(next.status)
		return
	}
	msg := map[string]any{"content": next.text}
	if next.tool != "" {
		msg["tool_calls"] = []any{map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": next.tool, "arguments": next.args}}}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}, "usage": map[string]any{"prompt_tokens": prompt, "completion_tokens": 3}})
}

// taught is the message a learning call holds.
func taught(body []byte) string {
	var r struct {
		Messages []struct{ Content string }
	}
	if json.Unmarshal(body, &r) != nil || len(r.Messages) == 0 {
		return ""
	}
	_, rest, _ := strings.Cut(r.Messages[len(r.Messages)-1].Content, "<<<\n")
	message, _, _ := strings.Cut(rest, "\n>>>")
	return message
}

func (m *model) task(name, answer string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tasks == nil {
		m.tasks = map[string]string{}
	}
	m.tasks[name] = answer
}

// sided are the side calls of a task.
func (m *model) sided(name string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, b := range m.side {
		if strings.Contains(b, "[task:"+name+"]") {
			out = append(out, b)
		}
	}
	return out
}

func (m *model) script(r ...reply) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queue, m.bodies = r, nil
}

func (m *model) asked() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.bodies...)
}
