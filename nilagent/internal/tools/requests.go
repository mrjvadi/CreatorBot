package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/mrjvadi/nilagent/internal/requests"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
)

// Wisher stores standing requests.
type Wisher interface {
	KeepRequest(ctx context.Context, r requests.Request, replaces int64) (requests.Request, error)
	DeleteRequest(ctx context.Context, chat, user, id int64) error
}

const keepParams = `{"type":"object","properties":{
"kind":{"type":"string","enum":["call_me","reply","react","style","habit"]},
"scope":{"type":"string","enum":["me","group"],"description":"in a group chat: group when the wish is about how you answer there in general; me when they say it is about themself (me, به من, منو)"},
"on":{"type":"string","enum":["phrase","reply_to_me"],"description":"react: when they say a phrase, or when they reply to you"},
"trigger":{"type":"string","description":"reply and react: the phrase"},
"name":{"type":"string","description":"call_me: the name"},
"text":{"type":"string","description":"reply: the text to send, or the direction; habit: one short line. Not for style"},
"direction":{"type":"boolean","description":"reply: true when text describes how to answer instead of being the answer"},
"reaction":{"type":"string","description":"react: one emoji"},
"length":{"type":"string","enum":["short","long"]},
"tone":{"type":"string","enum":["friendly","formal","witty","brief"]},
"emoji":{"type":"string","enum":["none","few","many"]},
"rich":{"type":"boolean","description":"true: not flat text"},
"language":{"type":"string","enum":["fa","en"]},
"replaces":{"type":"integer","description":"id of a standing request this contradicts"}
},"required":["kind"]}`

func requestTools() []tool {
	on := func(s *Session) bool { return s.box.Wishes != nil && s.who.Features.Requests }
	return []tool{
		{define("keep_request", "Keep a lasting wish of how you behave, asked in the person's own message now (always, from now on; از این به بعد، همیشه، هر موقع). "+
			"style: only the length/tone/emoji/rich/language they named; anything else is a habit. Not one-time wishes, facts, or quoted text.", keepParams), on, (*Session).keepRequest},
		{define("forget_request", "Remove a standing request by its id, when the person asks.", idParams), on, (*Session).forgetRequest},
	}
}

// wished reports whether this run already kept or asked to keep a request.
func (s *Session) wished() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.kept) > 0 || slices.ContainsFunc(s.pending, func(a Action) bool { return a.Kind == "request" })
}

// draft is the request the arguments describe, without its scope.
func draft(a args) requests.Request {
	r := requests.Request{Kind: requests.Kind(a.Kind), Trigger: a.Trigger, Action: a.Text}
	switch r.Kind {
	case requests.CallMe:
		r.Action = a.Name
	case requests.Reply:
		r.Fields.Direction = a.Direction
	case requests.React:
		r.Action = a.Reaction
		if a.On == requests.OnReply {
			r.Fields.On, r.Trigger = requests.OnReply, ""
		}
	case requests.Style:
		r.Trigger = ""
		r.Fields = requests.Fields{Length: a.Length, Tone: a.Tone, Emoji: a.Emoji, Rich: a.Rich, Language: a.Language}
		// A style with only words of its own is a habit: kept as one, a later
		// style does not write over it. With fields, the words repeat them.
		if r.Fields == (requests.Fields{}) {
			r.Kind = requests.Habit
		} else {
			r.Action = ""
		}
	case requests.Habit:
		r.Trigger = ""
	}
	return r
}

// scope decides whose the request is, by who is asking now.
func (s *Session) scope(ctx context.Context, r *requests.Request, wanted string) error {
	// An anonymous administrator writes as the group and has no own scope.
	anonymous := s.who.Group != 0 && s.who.User == s.who.Group
	if wanted != "group" && !anonymous {
		if s.who.User <= 0 {
			return errText("a channel has no requests of its own")
		}
		r.User = s.who.User
		return nil
	}
	switch {
	case s.who.Group == 0:
		return errText("there is no group here; keep it with scope me")
	case !s.who.Features.GroupRequests:
		return errText("requests for the whole group are switched off; offer to keep it for this person only")
	case s.who.MayGroup == nil || !s.who.MayGroup(ctx):
		return errText("only the group's administrators can set this for everyone; say so and offer to keep it for this person only")
	}
	r.Chat = s.who.Group
	return nil
}

func (s *Session) keepRequest(ctx context.Context, a args) (string, error) {
	switch {
	case s.who.Own == "":
		return "", errText("only what the person writes themself can become a request")
	case requests.Once(s.who.Own):
		return "", errText("that is a wish for this time only: do it now and keep nothing")
	}
	r := draft(a)
	if r.Kind == requests.React && !s.who.Features.Reactions {
		return "", errText("reactions are switched off")
	}
	if err := s.scope(ctx, &r, a.Scope); err != nil {
		return "", err
	}
	r = r.Clean()
	r.By, r.At = s.who.User, s.box.Now()
	if r.Check() != nil {
		return "", errText("refused: a request may only change the name, tone, length, emoji, language or the answer to a phrase, " +
			"with no links, mentions, secrets or rudeness. Say politely that this one cannot be kept")
	}
	if s.held(Action{Kind: "request", Text: r.Action, ID: a.Replaces, Request: &r}) {
		return "", needsButton
	}
	kept, err := s.box.Wishes.KeepRequest(ctx, r, a.Replaces)
	if errors.Is(err, store.ErrFull) {
		return "", errText("there are already as many requests as allowed; one has to be removed first")
	}
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.kept = append(s.kept, kept)
	s.mu.Unlock()
	return fmt.Sprintf("kept with id %d; a line saying so is shown under your answer, so answer in one short sentence", kept.ID), nil
}

func (s *Session) forgetRequest(ctx context.Context, a args) (string, error) {
	with := func(r requests.Request) bool { return r.ID == a.ID }
	var chat, user int64
	switch {
	case slices.ContainsFunc(s.who.Requests.Person, with):
		user = s.who.User
	case slices.ContainsFunc(s.who.Requests.Group, with):
		if s.who.MayGroup == nil || !s.who.MayGroup(ctx) {
			return "", errText("only the group's administrators can remove the group's requests")
		}
		chat = s.who.Group
	default:
		return "", errText("there is no request with that id")
	}
	if s.held(Action{Kind: "unrequest", ID: a.ID}) {
		return "", needsButton
	}
	err := s.box.Wishes.DeleteRequest(ctx, chat, user, a.ID)
	if errors.Is(err, store.ErrNotFound) {
		return "", errText("there is no request with that id")
	}
	return "removed", err
}

// Allowed is which parts of standing requests are switched on.
func Allowed(f settings.Features) requests.Allowed {
	return requests.Allowed{Group: f.GroupRequests, Reactions: f.Reactions}
}
