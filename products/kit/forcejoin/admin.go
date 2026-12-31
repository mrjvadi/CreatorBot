package forcejoin

import (
	"context"
	"errors"
	"strings"

	"github.com/mrjvadi/products/kit/joinlink"
	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/plantype"
)

// Repo is the lock storage a Service works on; *Store implements it.
type Repo interface {
	Locks(ctx context.Context) ([]Lock, error)
	Add(ctx context.Context, l Lock) (Lock, error)
	Patch(ctx context.Context, id int64, p Patch) (Lock, error)
	Delete(ctx context.Context, id int64) error
}

// Refusal is why a lock was not saved, as a code a panel translates.
type Refusal string

func (r Refusal) Error() string { return "forcejoin: " + string(r) }

// Service is what an owner does with locks, from the panel or the bot.
type Service struct {
	// Plan/PlanProvider: paid plan -> mandatory-join setting not used.
	Plan         string
	PlanProvider func() string
	Repo         Repo
	Verifier     Verifier
	// LinkName is the name of the invite links the bot makes.
	LinkName string
	// Supports says which optional parts the product's table has; a request
	// that uses another is refused before anything is done at Telegram.
	Supports Supports
}

// Supports is what a product's locks can hold beyond a plain mandatory chat.
type Supports struct{ Links, Modes, JoinRequests, MemberCaps bool }

func (s Supports) add(in AddInput) bool {
	return (s.Links || in.Kind != KindLink) && (s.Modes || in.Mode == "" || in.Mode == Mandatory) &&
		(s.MemberCaps || in.MemberCap == 0)
}

func (s Supports) change(in ChangeInput) bool {
	return (s.Modes || in.Mode == nil) && (s.JoinRequests || in.JoinRequest == nil) &&
		(s.MemberCaps || in.MemberCap == nil && !in.ResetProgress)
}

// AddInput is a new lock. Without a Source, a given URL is the owner's own and
// none means the bot makes it.
type AddInput struct {
	Kind      Kind
	Mode      Mode
	Ref       string
	Title     string
	URL       string
	Source    joinlink.Source
	MemberCap int
	CreatedBy int64
}

// Add verifies and stores a lock. public reports that the bot could not invite
// and the chat's public address was stored.
func (s Service) Add(ctx context.Context, in AddInput) (l Lock, public bool, err error) {
	plan := s.Plan
	if s.PlanProvider != nil {
		plan = s.PlanProvider()
	}
	if !plantype.Gate(plan) && in.Mode != Optional && in.Kind != KindLink {
		return Lock{}, false, Refusal("paid_plan_no_mandatory_join")
	}
	if !s.Supports.add(in) {
		return Lock{}, false, Refusal("invalid")
	}
	l = Lock{Kind: in.Kind, Mode: in.Mode, Title: cut(in.Title), MemberCap: in.MemberCap, CreatedBy: in.CreatedBy, Active: true}
	if in.Kind == KindLink {
		l.Mode, l.URL, l.Source = Optional, strings.TrimSpace(in.URL), joinlink.Own
		l, err = s.Repo.Add(ctx, l)
		return l, false, err
	}
	ref, ok := ParseRef(in.Ref)
	if !ok || s.Verifier.API == nil {
		return Lock{}, false, Refusal("invalid")
	}
	chat, res := s.Verifier.Resolve(ctx, ref)
	if res != CheckOK {
		return Lock{}, false, Refusal(res)
	}
	if in.Source == "" {
		in.Source = joinlink.Bot
		if strings.TrimSpace(in.URL) != "" {
			in.Source = joinlink.Own
		}
	}
	link, err := joinlink.Change(ctx, s.Verifier.API, joinlink.Chat{ID: chat.ID, Username: chat.Username, CanInvite: chat.CanInvite},
		joinlink.State{}, joinlink.Want{Source: in.Source, URL: in.URL, Name: s.LinkName})
	if err != nil {
		return Lock{}, false, err
	}
	l.ChatID, l.URL, l.Source = chat.ID, link.URL, link.Source
	if l.Title == "" {
		l.Title = cut(chat.Title)
	}
	l, err = s.Repo.Add(ctx, l)
	return l, link.Public, err
}

// cut trims a title to what a button holds.
func cut(title string) string {
	r := []rune(strings.TrimSpace(title))
	return string(r[:min(len(r), MaxTitle)])
}

// ChangeInput changes a lock; nil and false leave a field alone.
type ChangeInput struct {
	Title         *string
	URL           *string
	Source        *joinlink.Source
	Renew         bool
	Active        *bool
	Mode          *Mode
	MemberCap     *int
	JoinRequest   *bool
	ResetProgress bool
}

// want is the link the change asks for, given the stored one. ok is false when
// it asks for nothing new.
func (c ChangeInput) want(cur joinlink.State, name string) (joinlink.Want, bool) {
	w := joinlink.Want{Source: cur.Source, URL: cur.URL, Renew: c.Renew, Name: name}
	if c.URL != nil {
		w.URL = strings.TrimSpace(*c.URL)
	}
	switch {
	case c.Source != nil:
		w.Source = *c.Source
	case w.URL != cur.URL:
		w.Source = joinlink.Own // a typed link is the owner's
	}
	changed := w.Source != cur.Source || w.Renew && w.Source == joinlink.Bot || w.Source == joinlink.Own && w.URL != cur.URL
	return w, changed
}

// Change applies in. A refused or failed link changes nothing.
func (s Service) Change(ctx context.Context, id int64, in ChangeInput) (Lock, bool, error) {
	plan := s.Plan
	if s.PlanProvider != nil {
		plan = s.PlanProvider()
	}
	if !plantype.Gate(plan) {
		if in.Mode != nil && *in.Mode == Mandatory {
			return Lock{}, false, Refusal("paid_plan_no_mandatory_join")
		}
		if in.Active != nil && *in.Active {
			cur, err := s.Lock(ctx, id)
			if err != nil {
				return Lock{}, false, err
			}
			if cur.Kind == KindChat && cur.Mode == Mandatory && (in.Mode == nil || *in.Mode == Mandatory) {
				return Lock{}, false, Refusal("paid_plan_no_mandatory_join")
			}
		}
	}
	if !s.Supports.change(in) {
		return Lock{}, false, Refusal("invalid")
	}
	p := Patch{Title: in.Title, Active: in.Active, Mode: in.Mode, MemberCap: in.MemberCap, ResetProgress: in.ResetProgress}
	public := false
	if in.URL != nil || in.Source != nil || in.Renew || in.JoinRequest != nil {
		cur, err := s.Lock(ctx, id)
		if err != nil {
			return Lock{}, false, err
		}
		if public, err = s.changeLink(ctx, cur, in, &p); err != nil {
			return Lock{}, false, err
		}
	}
	l, err := s.Repo.Patch(ctx, id, p)
	return l, public, err
}

// changeLink puts the new link, and the join-request switch, into p.
func (s Service) changeLink(ctx context.Context, cur Lock, in ChangeInput, p *Patch) (public bool, err error) {
	state := joinlink.State{Source: cur.Source, URL: cur.URL}
	if want, changed := in.want(state, s.LinkName); changed {
		if s.Verifier.API == nil {
			return false, joinlink.ErrTelegram
		}
		chat, read := s.Verifier.current(ctx, cur.ChatID)
		res, err := joinlink.Change(ctx, s.Verifier.API, chat, state, want)
		// An unread chat has an unknown name, which is not "another channel".
		if !read && errors.Is(err, joinlink.ErrOtherChat) {
			return false, Refusal(CheckNoChat)
		}
		if err != nil {
			return false, err
		}
		p.Link, public, state = &res.State, res.Public, res.State
	}
	if in.JoinRequest == nil {
		return public, nil
	}
	p.JoinRequest = in.JoinRequest
	if !*in.JoinRequest {
		return public, nil
	}
	url := state.URL // the owner's own link must itself ask for approval
	if state.Source == joinlink.Bot {
		if url, err = s.Verifier.RequestLink(ctx, cur.ChatID, s.LinkName); err != nil {
			return false, err
		}
	} else if url == "" {
		return false, joinlink.ErrLinkRequired
	}
	p.RequestURL = &url
	return public, nil
}

// Lock reads one.
func (s Service) Lock(ctx context.Context, id int64) (Lock, error) {
	all, err := s.Repo.Locks(ctx)
	if err != nil {
		return Lock{}, err
	}
	for _, l := range all {
		if l.ID == id {
			return l, nil
		}
	}
	return Lock{}, pgstore.ErrNotFound
}
