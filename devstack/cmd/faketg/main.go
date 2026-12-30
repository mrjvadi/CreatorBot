// faketg is a tiny fake Telegram Bot API for the dev stack. It answers just
// enough for a bot to start: getMe, getUpdates (long poll, always empty) and
// "ok" for everything else. It logs method names only, never the token.
//
// getChatMember is deterministic, so the member-bot's answers can be asserted:
//
//	chat_id -1009999       400 "Bad Request: member list is inaccessible"
//	user_id ending in 2    {"status":"left"}
//	user_id ending in 3    {"status":"restricted","is_member":false}
//	any other user_id      {"status":"member"}   (ids ending in 1 are the
//	                       documented "member" case)
//
// Beyond that it is a small world (world.go): several bots, a history per
// chat, and a control API under /_ctl/ that lets a script act as a user.
package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const maxPoll = 25 * time.Second

// method extracts <method> from /bot<token>/<method>. ok is false for any
// other path shape.
func method(path string) (string, bool) {
	rest := strings.TrimPrefix(path, "/")
	if !strings.HasPrefix(rest, "bot") {
		return "", false
	}
	i := strings.Index(rest, "/")
	if i < 0 || i == len(rest)-1 {
		return "", false
	}
	return strings.Trim(rest[i+1:], "/"), true
}

// timeout reads the long-poll timeout from query, form or JSON body.
func timeout(r *http.Request) time.Duration {
	v := r.URL.Query().Get("timeout")
	if v == "" {
		ct := r.Header.Get("Content-Type")
		switch {
		case strings.HasPrefix(ct, "application/json"):
			var b map[string]any
			if json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(&b) == nil {
				switch t := b["timeout"].(type) {
				case float64:
					v = strconv.Itoa(int(t))
				case string:
					v = t
				}
			}
		default:
			_ = r.ParseForm()
			v = r.PostForm.Get("timeout")
		}
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0
	}
	d := time.Duration(n) * time.Second
	if d > maxPoll {
		d = maxPoll
	}
	return d
}

// theWorld is the one fake Telegram this process serves (see world.go).
var theWorld = newWorld()

func handler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		w.WriteHeader(http.StatusOK)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/_ctl/") {
		theWorld.control(w, r)
		return
	}
	m, ok := method(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	log.Printf("method=%s", m)
	w.Header().Set("Content-Type", "application/json")
	if m == "getChatMember" {
		chatMember(w, r)
		return
	}
	theWorld.api(w, r, tokenOf(r.URL.Path), m)
}

// tokenOf extracts <token> from /bot<token>/<method>.
func tokenOf(path string) string {
	rest := strings.TrimPrefix(path, "/bot")
	i := strings.Index(rest, "/")
	if i < 0 {
		return ""
	}
	return rest[:i]
}

// blindChat is a chat the bot cannot see into.
const blindChat = -1009999

// chatMember answers getChatMember from the ids alone (see the file comment).
func chatMember(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ChatID int64 `json:"chat_id"`
		UserID int64 `json:"user_id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&b) != nil || b.UserID == 0 {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: invalid request"}`))
		return
	}
	if b.ChatID == blindChat {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: member list is inaccessible"}`))
		return
	}
	user := `"user":{"id":` + strconv.FormatInt(b.UserID, 10) + `,"is_bot":false,"first_name":"U"}`
	switch b.UserID % 10 {
	case 2:
		_, _ = w.Write([]byte(`{"ok":true,"result":{"status":"left",` + user + `}}`))
	case 3:
		_, _ = w.Write([]byte(`{"ok":true,"result":{"status":"restricted","is_member":false,` + user + `}}`))
	default:
		_, _ = w.Write([]byte(`{"ok":true,"result":{"status":"member",` + user + `}}`))
	}
}

func main() {
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	if err := theWorld.loadEnv(os.Getenv("FAKETG_BOTS")); err != nil {
		log.Fatal(err)
	}
	log.Printf("faketg listening on %s", addr)
	srv := &http.Server{Addr: addr, Handler: http.HandlerFunc(handler), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
