// Package accounts manages the per-account data directories under
// TGAGENT_HOME/accounts/<name>/. Each one holds what a single-account data
// directory held before: session, api credentials, key, policy, audit,
// downloads, outbox and the lock.
package accounts

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/mrjvadi/tgagent/internal/home"
)

var nameRE = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// ValidName reports whether s is a legal account name. This is the only gate
// between user input and a directory name, so it is strict.
func ValidName(s string) bool { return nameRE.MatchString(s) }

// Store is the accounts directory.
type Store struct{ Root home.Home }

// NewStore resolves TGAGENT_HOME.
func NewStore() (Store, error) {
	h, err := home.Resolve()
	return Store{Root: h}, err
}

func (s Store) accountsDir() string { return filepath.Join(s.Root.Dir, "accounts") }

// Ensure creates the root and accounts directories (0700) and checks them.
func (s Store) Ensure() error {
	if err := s.Root.Ensure(); err != nil {
		return err
	}
	return home.Home{Dir: s.accountsDir()}.Ensure()
}

// Home returns the data directory of an account (name validated, no creation).
func (s Store) Home(name string) (home.Home, error) {
	if !ValidName(name) {
		return home.Home{}, fmt.Errorf("invalid account name %q: use 1-32 characters from a-z, 0-9, _ and -", name)
	}
	return home.Home{Dir: filepath.Join(s.accountsDir(), name)}, nil
}

// Exists reports whether the account directory exists.
func (s Store) Exists(name string) bool {
	h, err := s.Home(name)
	if err != nil {
		return false
	}
	st, err := os.Stat(h.Dir)
	return err == nil && st.IsDir()
}

// Create makes a new account directory (0700). It fails if it already exists.
func (s Store) Create(name string) (home.Home, error) {
	h, err := s.Home(name)
	if err != nil {
		return h, err
	}
	if err := s.Ensure(); err != nil {
		return h, err
	}
	if err := os.Mkdir(h.Dir, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return h, fmt.Errorf("account %q already exists", name)
		}
		return h, err
	}
	return h, os.Chmod(h.Dir, 0o700)
}

// List returns the account names, sorted.
func (s Store) List() ([]string, error) {
	ents, err := os.ReadDir(s.accountsDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() && ValidName(e.Name()) {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

// Resolve picks the account: the explicit name, else TGAGENT_ACCOUNT, else the
// only existing account. Several accounts without a choice is an error that
// lists them.
func (s Store) Resolve(flag string) (string, home.Home, error) {
	name := flag
	if name == "" {
		name = os.Getenv("TGAGENT_ACCOUNT")
	}
	if name != "" {
		h, err := s.Home(name)
		if err != nil {
			return "", h, err
		}
		if !s.Exists(name) {
			return "", h, fmt.Errorf("account %q does not exist (existing: %s)", name, s.describe())
		}
		return name, h, nil
	}
	names, err := s.List()
	if err != nil {
		return "", home.Home{}, err
	}
	switch len(names) {
	case 0:
		return "", home.Home{}, errors.New("no accounts yet: run `tgagent login --account NAME` or `tgagent web`")
	case 1:
		h, _ := s.Home(names[0])
		return names[0], h, nil
	}
	return "", home.Home{}, fmt.Errorf("several accounts exist (%s): choose one with --account NAME or TGAGENT_ACCOUNT", strings.Join(names, ", "))
}

func (s Store) describe() string {
	names, _ := s.List()
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// Remove deletes an account directory. Callers must hold the account lock.
func (s Store) Remove(name string) error {
	h, err := s.Home(name)
	if err != nil {
		return err
	}
	return os.RemoveAll(h.Dir)
}

// Config is the per-account config.json (0600).
type Config struct {
	Proxy    string `json:"proxy,omitempty"`   // socks5://[user:pass@]host:port
	Display  string `json:"display,omitempty"` // name from get_me at login
	Username string `json:"username,omitempty"`
	// Tags are tag ids (tags.json). Additive: a config without the field loads
	// as before, and a binary that predates tags ignores it (LoadConfig does
	// not reject unknown fields), so a rollback cannot lock an account out;
	// that binary just does not see the tags.
	Tags []string `json:"tags,omitempty"`
}

const configFile = "config.json"

// LoadConfig reads the account config (missing file = zero value).
func LoadConfig(h home.Home) (Config, error) {
	p := h.Path(configFile)
	if err := home.CheckFile(p, 0o077); err != nil {
		return Config{}, err
	}
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return Config{}, fmt.Errorf("%s is invalid", p)
	}
	return c, nil
}

// SaveConfig writes the account config atomically.
func SaveConfig(h home.Home, c Config) error {
	raw, _ := json.MarshalIndent(c, "", "  ")
	return home.WriteAtomic(h.Path(configFile), raw, 0o600)
}

// EffectiveProxy is the account proxy, falling back to TGAGENT_PROXY.
func EffectiveProxy(h home.Home) string {
	if c, err := LoadConfig(h); err == nil && c.Proxy != "" {
		return c.Proxy
	}
	return os.Getenv("TGAGENT_PROXY")
}

// MaskProxy hides credentials for display: socks5://***@host:port.
func MaskProxy(p string) string {
	if i := strings.Index(p, "@"); i > 0 {
		if j := strings.Index(p, "://"); j >= 0 && j < i {
			return p[:j+3] + "***@" + p[i+1:]
		}
	}
	return p
}

// State is the small mutable per-account state the daemon keeps (state.json).
type State struct {
	LastUsed   time.Time `json:"last_used,omitempty"`
	FloodUntil time.Time `json:"flood_until,omitempty"`
}

const stateFile = "state.json"

// LoadState reads state.json (missing = zero).
func LoadState(h home.Home) State {
	var st State
	if raw, err := os.ReadFile(h.Path(stateFile)); err == nil {
		_ = json.Unmarshal(raw, &st)
	}
	return st
}

// SaveState writes state.json atomically.
func SaveState(h home.Home, st State) error {
	raw, _ := json.Marshal(st)
	return home.WriteAtomic(h.Path(stateFile), raw, 0o600)
}
