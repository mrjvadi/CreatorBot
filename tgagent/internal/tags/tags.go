// Package tags stores the tag definitions (tags.json in TGAGENT_DATA) and turns
// the tags of an account into policy layers. See TAGS.md.
//
// Reading is per use and never cached, so a changed or removed tag applies to
// the very next policy decision. A tags.json that cannot be read grants nothing
// (T6): the account keeps only its own policy, an error is logged, the daemon
// keeps serving.
package tags

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/policy"
)

// FileName is the tag definitions file inside the data directory root.
const FileName = "tags.json"

// Policy is what a tag adds or limits. Same shape and meaning as the contract.
type Policy struct {
	WriteAllow             []string `json:"write_allow"`
	Callers                []string `json:"callers"`
	MaxNewRecipientsPerDay int      `json:"max_new_recipients_per_day"`
	FloodWaitCapSeconds    int      `json:"flood_wait_cap_seconds"`
}

// Group is a chat a tag keeps its accounts in.
type Group struct {
	ChatID  int64  `json:"chat_id"`
	Title   string `json:"title,omitempty"`
	Inviter string `json:"inviter"`
}

// Tag is one tag. ID never changes (rename-safe); Version increases on every save.
type Tag struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Version   int       `json:"version"`
	Policy    Policy    `json:"policy"`
	Groups    []Group   `json:"groups"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	UpdatedBy int64     `json:"updated_by,omitempty"` // operator telegram id
}

// File is tags.json.
type File struct {
	Tags []Tag `json:"tags"`
}

// Find returns the index of the tag with this id, or -1.
func (f File) Find(id string) int {
	for i := range f.Tags {
		if f.Tags[i].ID == id {
			return i
		}
	}
	return -1
}

// NameKey is the case-insensitive uniqueness key of a name.
func NameKey(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// NameTaken reports whether another tag (not skipID) has this name.
func (f File) NameTaken(name, skipID string) bool {
	k := NameKey(name)
	for _, t := range f.Tags {
		if t.ID != skipID && NameKey(t.Name) == k {
			return true
		}
	}
	return false
}

// Load reads tags.json under root. A missing file is an empty set.
func Load(root home.Home) (File, error) {
	p := root.Path(FileName)
	if err := home.CheckFile(p, 0o022); err != nil {
		return File{}, err
	}
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return File{}, nil
	}
	if err != nil {
		return File{}, err
	}
	var f File
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return File{}, fmt.Errorf("%s is invalid: %w", p, err)
	}
	seen := map[string]bool{}
	for _, t := range f.Tags {
		if t.ID == "" || seen[t.ID] {
			return File{}, fmt.Errorf("%s is invalid: bad or repeated tag id", p)
		}
		seen[t.ID] = true
	}
	return f, nil
}

// Save writes tags.json atomically (0600, fsync + rename).
func Save(root home.Home, f File) error {
	if f.Tags == nil {
		f.Tags = []Tag{}
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return home.WriteAtomic(root.Path(FileName), append(raw, '\n'), 0o600)
}

// Layer is what the tag contributes to an account's effective policy: its own
// write_allow plus the chat ids of its groups, its callers and its limits.
func (t Tag) Layer() policy.Layer {
	allow := append([]string{}, t.Policy.WriteAllow...)
	for _, g := range t.Groups {
		allow = append(allow, strconv.FormatInt(g.ChatID, 10))
	}
	return policy.Layer{ID: t.ID, Name: t.Name, WriteAllow: allow, Callers: append([]string{}, t.Policy.Callers...),
		MaxNewRecipientsPerDay: t.Policy.MaxNewRecipientsPerDay, FloodWaitCapSeconds: t.Policy.FloodWaitCapSeconds}
}

// Reader turns an account's tag ids into layers, reading tags.json each time.
type Reader struct {
	Root home.Home
	Log  *slog.Logger

	mu      sync.Mutex
	lastErr string
	lastAt  time.Time
}

// Layers returns the layers of the given tag ids, in order. Unknown ids are
// ignored; an unreadable tags.json yields none (and one logged error a minute).
func (r *Reader) Layers(ids []string) []policy.Layer {
	if len(ids) == 0 {
		return nil
	}
	f, err := Load(r.Root)
	if err != nil {
		r.logOnce(err)
		return nil
	}
	var out []policy.Layer
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if i := f.Find(id); i >= 0 {
			out = append(out, f.Tags[i].Layer())
		}
	}
	return out
}

func (r *Reader) logOnce(err error) {
	if r.Log == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	msg := err.Error()
	if msg == r.lastErr && time.Since(r.lastAt) < time.Minute {
		return
	}
	r.lastErr, r.lastAt = msg, time.Now()
	r.Log.Error("tags.json cannot be read: tags grant nothing until it is fixed", "err", msg)
}
