package tags

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/mrjvadi/tgagent/internal/home"
)

// JoinsFileName is the persisted join queue (survives a restart). It holds ids,
// account names, statuses and stable reasons: never an invite link or hash.
const JoinsFileName = "tag_joins.json"

// Entry is the state of one (tag, group, account) join.
type Entry struct {
	Tag      string    `json:"tag"`
	Chat     int64     `json:"chat"`
	Account  string    `json:"account"`
	Status   string    `json:"status"` // queued | joined | failed
	Reason   string    `json:"reason,omitempty"`
	Attempts int       `json:"attempts,omitempty"`
	Floods   int       `json:"floods,omitempty"` // FLOOD_WAIT reschedules (do not count as attempts)
	NextAt   time.Time `json:"next_at,omitempty"`
	Updated  time.Time `json:"updated,omitempty"`
	Actor    int64     `json:"actor,omitempty"` // operator who configured it (audit)
}

// Joins is tag_joins.json.
type Joins struct {
	Entries []Entry `json:"entries"`
	// LastJoinAt is when the last attempt started: the daemon-wide pace.
	LastJoinAt time.Time `json:"last_join_at,omitempty"`
	// FloodUntil is the end of the last FLOOD_WAIT seen while joining.
	FloodUntil time.Time `json:"flood_until,omitempty"`
	// Titles are chat titles learned from Telegram, by chat id.
	Titles map[string]string `json:"titles,omitempty"`
}

// Find returns the index of the entry, or -1.
func (j Joins) Find(tag string, chat int64, account string) int {
	for i, e := range j.Entries {
		if e.Tag == tag && e.Chat == chat && e.Account == account {
			return i
		}
	}
	return -1
}

// LoadJoins reads the queue; missing or unreadable is empty (the reconciler
// rebuilds it, and at worst re-queues joins that are already done, which are
// harmless: already a member is success).
func LoadJoins(root home.Home) (Joins, error) {
	raw, err := os.ReadFile(root.Path(JoinsFileName))
	if errors.Is(err, os.ErrNotExist) {
		return Joins{}, nil
	}
	if err != nil {
		return Joins{}, err
	}
	var j Joins
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&j); err != nil {
		return Joins{}, err
	}
	return j, nil
}

// SaveJoins writes the queue atomically (0600).
func SaveJoins(root home.Home, j Joins) error {
	if j.Entries == nil {
		j.Entries = []Entry{}
	}
	raw, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	return home.WriteAtomic(root.Path(JoinsFileName), append(raw, '\n'), 0o600)
}
