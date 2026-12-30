// Package directory answers "which bots does this person administer, and
// where is each one's admin address".
//
// Today the answer comes from a JSON file the operator maintains. The right
// source is creator — it knows every instance, its owner and its server — and
// when creator has an API for it (creator/REVIEW.md §3.8) this package gets a
// second implementation and the file goes away. The interface is what lets
// that happen without the hub noticing.
//
// The hub uses the listing for two things: to show a person their bots, and
// as a first gate before proxying. It is not the last gate: the product
// checks its own admin table too, so a stale file cannot let someone into a
// bot they were removed from.
package directory

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
)

// Bot is one instance as the hub sees it.
type Bot struct {
	Instance string `json:"instance"`
	Product  string `json:"product"`
	Title    string `json:"title"`

	// PublicID is the uuid the customer's browser uses instead of Instance.
	// Empty from a creator that predates it (the hub then shows Instance).
	PublicID string `json:"public_id,omitempty"`

	// AdminURL is the instance's internal admin address, e.g.
	// http://192.0.2.7:8081. Never public.
	AdminURL string `json:"admin_url"`

	// Admins are the Telegram ids allowed in. The product re-checks.
	Admins []int64 `json:"admins"`
}

// Directory is what the hub asks.
type Directory interface {
	// BotsFor lists the bots a person may administer.
	BotsFor(ctx context.Context, telegramID int64) ([]Bot, error)

	// Bot finds one instance, and whether the person may administer it.
	Bot(ctx context.Context, instance string, telegramID int64) (Bot, bool, error)
}

// File is a directory read from JSON. It reloads on every call so an edit
// takes effect without a restart; the file is small and the hub is not busy.
type File struct {
	path string
	mu   sync.Mutex
}

// NewFile builds one, checking the file parses now rather than on the first
// request.
func NewFile(path string) (*File, error) {
	f := &File{path: path}
	if _, err := f.load(); err != nil {
		return nil, err
	}
	return f, nil
}

type fileShape struct {
	Bots []Bot `json:"bots"`
}

func (f *File) load() ([]Bot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, err := os.ReadFile(f.path)
	if err != nil {
		return nil, fmt.Errorf("directory: read %s: %w", f.path, err)
	}
	var s fileShape
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("directory: parse %s: %w", f.path, err)
	}
	for _, b := range s.Bots {
		switch {
		case b.Instance == "":
			return nil, fmt.Errorf("directory: a bot has no instance")
		case !strings.HasPrefix(b.AdminURL, "http://") && !strings.HasPrefix(b.AdminURL, "https://"):
			return nil, fmt.Errorf("directory: bot %s: admin_url %q is not a URL", b.Instance, b.AdminURL)
		}
	}
	return s.Bots, nil
}

// BotsFor lists.
func (f *File) BotsFor(_ context.Context, telegramID int64) ([]Bot, error) {
	all, err := f.load()
	if err != nil {
		return nil, err
	}
	var out []Bot
	for _, b := range all {
		if allows(b, telegramID) {
			out = append(out, b)
		}
	}
	return out, nil
}

// Bot finds one.
func (f *File) Bot(_ context.Context, instance string, telegramID int64) (Bot, bool, error) {
	all, err := f.load()
	if err != nil {
		return Bot{}, false, err
	}
	for _, b := range all {
		if b.Instance == instance {
			return b, allows(b, telegramID), nil
		}
	}
	return Bot{}, false, nil
}

func allows(b Bot, id int64) bool {
	for _, a := range b.Admins {
		if a == id {
			return true
		}
	}
	return false
}

// ── from creator ───────────────────────────────────────────────────────────

// Lister is the slice of the console the creator-backed directory needs.
type Lister interface {
	Instances(ctx context.Context, user string) (creatorv1.InstanceList, error)
	Instance(ctx context.Context, instance, user string) (creatorv1.Instance, error)
}

// Creator answers from creator's instances: a person administers the bots
// they rent. It is the production directory; File is for development.
type Creator struct{ c Lister }

// FromCreator builds one.
func FromCreator(c Lister) *Creator { return &Creator{c: c} }

func user(id int64) string { return fmt.Sprintf("user:%d", id) }

func fromInstance(i creatorv1.Instance, id int64) Bot {
	title := i.Title
	if title == "" {
		title = "@" + i.Username
	}
	return Bot{Instance: i.ID, PublicID: i.PublicID, Product: i.Product, Title: title, AdminURL: i.AdminURL, Admins: []int64{id}}
}

// BotsFor lists what the person rents and can open: an instance with no
// admin address yet (still starting) is listed, so the console can show it,
// but the proxy refuses it below.
func (d *Creator) BotsFor(ctx context.Context, telegramID int64) ([]Bot, error) {
	list, err := d.c.Instances(ctx, user(telegramID))
	if err != nil {
		return nil, fmt.Errorf("directory: %w", err)
	}
	out := make([]Bot, 0, len(list.Items))
	for _, i := range list.Items {
		out = append(out, fromInstance(i, telegramID))
	}
	return out, nil
}

// Bot answers for one instance; creator answers only for its owner, and
// "not yours" is "not found" on both sides.
func (d *Creator) Bot(ctx context.Context, instance string, telegramID int64) (Bot, bool, error) {
	i, err := d.c.Instance(ctx, instance, user(telegramID))
	if err != nil {
		if errorsv1.CodeOf(err) == errorsv1.CodeNotFound {
			return Bot{}, false, nil
		}
		return Bot{}, false, fmt.Errorf("directory: %w", err)
	}
	return fromInstance(i, telegramID), true, nil
}
