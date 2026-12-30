// Package audit writes the append-only JSONL audit log. Entries carry
// metadata only: never message text, buttons, phone numbers or tokens.
package audit

import (
	"encoding/json"
	"os"
	"sync"
	"time"

	"github.com/mrjvadi/tgagent/internal/home"
)

// Entry is one audit line. Peer is the resolved Bot-API style id, plus the
// username when known; never raw user input.
type Entry struct {
	Time       time.Time `json:"time"`
	Tool       string    `json:"tool"`
	Peer       string    `json:"peer,omitempty"`
	MessageID  int       `json:"message_id,omitempty"`
	Caller     string    `json:"caller,omitempty"` // service id (daemon calls)
	Actor      int64     `json:"actor,omitempty"`  // operator telegram id (admin actions)
	Outcome    string    `json:"outcome"`
	DurationMS int64     `json:"duration_ms"`
}

// Logger appends entries to audit.log (mode 0600).
type Logger struct {
	path string
	mu   sync.Mutex
}

// New builds a Logger for the data directory.
func New(h home.Home) *Logger { return &Logger{path: h.Path("audit.log")} }

// Log appends one entry. Failures are returned but callers do not abort on them.
func (l *Logger) Log(e Entry) error {
	if l == nil {
		return nil
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(raw, '\n'))
	return err
}
