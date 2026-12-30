// Package policy decides which peers the account may write to, join or click
// in. Reads are never restricted. The decision is made on the *resolved*
// peer (numeric id and real username), never on the string the caller typed.
package policy

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/toolerr"
)

// FileName is the policy file inside the data directory.
const FileName = "policy.json"

// DefaultMaxNewRecipients is the per-day distinct recipient cap.
const DefaultMaxNewRecipients = 10

// Kinds of target.
const (
	KindUser    = "user"
	KindBot     = "bot"
	KindChat    = "chat"
	KindChannel = "channel"
	KindSaved   = "saved"
	KindInvite  = "invite" // a private invite link not yet joined
)

// Target is a resolved peer to be checked.
type Target struct {
	Kind     string
	ID       int64 // Bot-API style id (channels -100..., chats -...)
	Username string
	Invite   string // invite hash for KindInvite
}

// Policy is the parsed policy.json.
type Policy struct {
	// WriteAllow entries: "*", "bots", "me", "@username", "t.me/username",
	// a numeric id, or "+invitehash". nil means "use the default".
	WriteAllow *[]string `json:"write_allow"`
	// MaxNewRecipientsPerDay caps distinct peers written to per UTC day.
	MaxNewRecipientsPerDay int `json:"max_new_recipients_per_day"`
	// Callers are the service ids that may use this account through the
	// tgagent daemon (svc.v1.tgagent.call). Default: none.
	Callers []string `json:"callers"`
	// SendFileDirs are extra directories send_file may upload from.
	SendFileDirs []string `json:"send_file_dirs"`
	// FloodWaitCapSeconds is the longest FLOOD_WAIT we sleep through.
	FloodWaitCapSeconds int `json:"flood_wait_cap_seconds"`

	path string
	// viaTags is set by Effective when tags were applied; it only changes the
	// wording of the refusal message.
	viaTags bool
}

// Default is used when policy.json is absent: Saved Messages only.
func Default(path string) Policy { return Policy{path: path} }

// Load reads policy.json (absent file means Default).
func Load(h home.Home) (Policy, error) {
	p := h.Path(FileName)
	if err := home.CheckFile(p, 0o022); err != nil {
		return Policy{}, err
	}
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return Default(p), nil
	}
	if err != nil {
		return Policy{}, err
	}
	var pol Policy
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&pol); err != nil {
		return Policy{}, fmt.Errorf("%s is invalid: %w", p, err)
	}
	pol.path = p
	return pol, nil
}

// Path is the policy file location (for error messages).
func (p Policy) Path() string { return p.path }

// MaxRecipients returns the effective daily cap.
func (p Policy) MaxRecipients() int {
	if p.MaxNewRecipientsPerDay > 0 {
		return p.MaxNewRecipientsPerDay
	}
	return DefaultMaxNewRecipients
}

// FloodCapSeconds returns the effective FLOOD_WAIT sleep cap.
func (p Policy) FloodCapSeconds() int {
	if p.FloodWaitCapSeconds > 0 {
		return p.FloodWaitCapSeconds
	}
	return 60
}

func (p Policy) entries() []string {
	if p.WriteAllow == nil {
		return []string{"me"}
	}
	return *p.WriteAllow
}

func normUsername(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	for _, pre := range []string{"t.me/", "telegram.me/", "telegram.dog/"} {
		s = strings.TrimPrefix(s, pre)
	}
	s = strings.TrimPrefix(s, "@")
	return strings.ToLower(s)
}

// AllowWrite returns nil if writing to / joining / clicking in t is allowed.
func (p Policy) AllowWrite(t Target) error {
	for _, e := range p.entries() {
		e = strings.TrimSpace(e)
		switch {
		case e == "*":
			return nil
		case strings.EqualFold(e, "bots"):
			if t.Kind == KindBot {
				return nil
			}
		case strings.EqualFold(e, "me"), strings.EqualFold(e, "saved"):
			if t.Kind == KindSaved {
				return nil
			}
		case strings.HasPrefix(e, "+"):
			if t.Kind == KindInvite && t.Invite != "" && t.Invite == strings.TrimPrefix(e, "+") {
				return nil
			}
		default:
			if id, err := strconv.ParseInt(e, 10, 64); err == nil {
				if t.Kind != KindInvite && t.ID == id {
					return nil
				}
				continue
			}
			if u := normUsername(e); u != "" && t.Username != "" && u == strings.ToLower(t.Username) {
				return nil
			}
		}
	}
	where := ""
	if p.viaTags {
		where = " (or to the write_allow of one of this account's tags in the panel)"
	}
	return toolerr.New(toolerr.PolicyRefused,
		"write to %s refused by policy (default allows only Saved Messages). To allow it deliberately, the owner adds %s to \"write_allow\" in %s%s",
		describe(t), suggest(t), p.path, where)
}

func describe(t Target) string {
	switch {
	case t.Kind == KindInvite:
		return "a private invite link"
	case t.Username != "":
		return t.Kind + " @" + t.Username
	default:
		return fmt.Sprintf("%s %d", t.Kind, t.ID)
	}
}

// suggest is the exact JSON string the owner would add to write_allow.
func suggest(t Target) string {
	switch {
	case t.Kind == KindInvite:
		return `"+` + t.Invite + `"`
	case t.Username != "":
		return `"@` + t.Username + `"`
	default:
		return fmt.Sprintf(`"%d"`, t.ID)
	}
}

var (
	entryUserRE   = regexp.MustCompile(`^@?[A-Za-z][A-Za-z0-9_]{3,31}$`)
	entryInviteRE = regexp.MustCompile(`^\+[A-Za-z0-9_-]{6,64}$`)
)

// ValidateEntry checks one write_allow entry.
func ValidateEntry(e string) error {
	e = strings.TrimSpace(e)
	switch strings.ToLower(e) {
	case "*", "bots", "me", "saved":
		return nil
	}
	if _, err := strconv.ParseInt(e, 10, 64); err == nil && !strings.HasPrefix(e, "+") {
		return nil
	}
	if entryUserRE.MatchString(e) || entryInviteRE.MatchString(e) {
		return nil
	}
	return fmt.Errorf("invalid write_allow entry %q", e)
}

// Validate checks the whole policy (used by the web console before saving).
func (p Policy) Validate() error {
	if p.WriteAllow != nil {
		if len(*p.WriteAllow) > 200 {
			return errors.New("too many write_allow entries")
		}
		for _, e := range *p.WriteAllow {
			if err := ValidateEntry(e); err != nil {
				return err
			}
		}
	}
	if len(p.Callers) > 50 {
		return errors.New("too many callers")
	}
	for _, c := range p.Callers {
		if !ValidCallerID(c) {
			return fmt.Errorf("invalid caller service id %q", c)
		}
	}
	if p.MaxNewRecipientsPerDay < 0 || p.MaxNewRecipientsPerDay > 1000 {
		return errors.New("max_new_recipients_per_day must be between 0 and 1000")
	}
	if p.FloodWaitCapSeconds < 0 || p.FloodWaitCapSeconds > 600 {
		return errors.New("flood_wait_cap_seconds must be between 0 and 600")
	}
	return nil
}

// Save validates and writes policy.json atomically (0600). Only the owner's
// web console calls this; no MCP tool can reach it.
func Save(h home.Home, p Policy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if p.WriteAllow == nil {
		d := []string{"me"}
		p.WriteAllow = &d
	}
	raw, _ := json.MarshalIndent(p, "", "  ")
	return home.WriteAtomic(h.Path(FileName), append(raw, '\n'), 0o600)
}

// WithPath returns the policy with its file path set (for messages).
func (p Policy) WithPath(path string) Policy { p.path = path; return p }

var callerRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)

// ValidCallerID reports whether s can be a service id in Callers. Per-customer
// bot instances (bot_*) are never callers.
func ValidCallerID(s string) bool { return callerRE.MatchString(s) && !strings.HasPrefix(s, "bot_") }

// AllowCaller reports whether the service id may use the account at all.
func (p Policy) AllowCaller(id string) bool {
	for _, c := range p.Callers {
		if c == id {
			return true
		}
	}
	return false
}
