package bot

import (
	"context"
	"errors"
	"slices"

	"github.com/mrjvadi/nilagent/internal/agent"
	"github.com/mrjvadi/nilagent/internal/calls"
	"github.com/mrjvadi/nilagent/internal/requests"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/tools"
)

// standing are the standing requests in force for a visit: the person's own
// and, in a group, the group's. They are checked again on the way out of the
// database.
func (b *Bot) standing(ctx context.Context, v visit) (requests.Set, error) {
	var out requests.Set
	if !v.set.Features.Requests {
		return out, nil
	}
	var err error
	if v.user.ID > 0 {
		if out.Person, err = b.c.Store.Requests(ctx, 0, v.user.ID); err != nil {
			return out, err
		}
	}
	if v.group != nil {
		if out.Group, err = b.c.Store.Requests(ctx, v.chat, 0); err != nil {
			return out, err
		}
	}
	return out.Usable(tools.Allowed(v.set.Features)), nil
}

// adjusted is the visit with what the requests change in how it is answered.
func adjusted(v visit, e requests.Effect) visit {
	if e.Tone != "" {
		v.set.Persona.Tone = e.Tone
	}
	if e.Language != "" {
		v.set.Persona.Language, v.person.Lang = e.Language, e.Language
	}
	if e.Rich != nil && !*e.Rich {
		v.set.Features.RichAnswers = false
	}
	return v
}

// obey does what a message sets off by code: at most one reaction or reply. It
// reports whether nothing else is to be done, and otherwise returns the request
// with the direction the model is to follow.
func (b *Bot) obey(ctx context.Context, v visit, r request) (bool, request, error) {
	if !r.own && !r.replyToMe || r.document != nil || r.media != nil {
		return false, r, nil
	}
	set, err := b.standing(ctx, v)
	if err != nil {
		return false, r, err
	}
	text := ""
	if r.own {
		var group settings.Group
		if v.group != nil {
			group = v.group.Settings
		}
		text = calls.Without(r.text, names(v.set, group))
	}
	fired, ok := set.Fire(requests.Message{Text: text, ReplyToMe: r.replyToMe})
	if !ok {
		return false, r, nil
	}
	f := fired.Request
	switch {
	case f.Kind == requests.React:
		b.react(ctx, v, f.Action)
		if !fired.Whole {
			return false, r, nil
		}
		return true, r, b.record(ctx, v, r, "")
	case f.Fields.Direction:
		r.direction = f.Action
		return false, r, nil
	}
	return true, r, b.fixed(ctx, v, r, f.Action)
}

// fixed sends a reply somebody asked for, through the same last checks as an
// answer of the model.
func (b *Bot) fixed(ctx context.Context, v visit, r request, text string, by ...string) error {
	switch {
	case b.c.Leaks.Leaks(text):
		b.c.Log.Error("an answer carrying a secret was withheld")
		text = v.words.T("answer.withheld")
	case agent.ExposesPolicy(text, v.set.Persona.Rules):
		text = v.words.T("answer.rules")
	}
	if _, err := b.sendReply(ctx, v, escape(text), nil); err != nil {
		return err
	}
	return b.record(ctx, v, r, text, by...)
}

// record counts an answer made without the model and keeps the exchange.
func (b *Bot) record(ctx context.Context, v visit, r request, answer string, by ...string) error {
	now := b.c.Now()
	run := store.Run{User: v.user.ID, Chat: v.runChat(), Started: now, Outcome: store.OK, Tools: by}
	var err error
	if answer != "" {
		err = b.c.Store.AddExchange(ctx, v.talk(), r.text, answer, []string{}, now)
	}
	return errors.Join(err, b.c.Store.AddRun(ctx, run))
}

// react puts the emoji on the message; where Telegram does not take it as a
// reaction, it is sent as a reply.
func (b *Bot) react(ctx context.Context, v visit, emoji string) {
	if requests.Reaction(emoji) && v.reply != 0 {
		err := b.c.TG.SetMessageReaction(ctx, v.chat, v.reply, emoji)
		if err == nil {
			return
		}
		b.c.Log.Info("setMessageReaction", "err", err)
	}
	if _, err := b.sendReply(ctx, v, escape(emoji), nil); err != nil {
		b.c.Log.Info("send", "err", err)
	}
}

// mayKeep reports whether the visit may store r now.
func (b *Bot) mayKeep(ctx context.Context, v visit, r requests.Request) bool {
	f := v.set.Features
	switch {
	case !f.Requests || r.Check() != nil || r.Kind == requests.React && !f.Reactions:
		return false
	case r.Chat == 0:
		return r.User == v.user.ID
	}
	return f.GroupRequests && v.group != nil && r.Chat == v.chat && b.groupAdmin(ctx, v)
}

// ownRequest finds which scope of the visit the request id is in, for whoever
// may remove it: the person their own, an administrator the group's.
func (b *Bot) ownRequest(ctx context.Context, v visit, id int64) (requests.Request, bool, error) {
	with := func(r requests.Request) bool { return r.ID == id }
	if v.user.ID > 0 {
		list, err := b.c.Store.Requests(ctx, 0, v.user.ID)
		if i := slices.IndexFunc(list, with); err != nil || i >= 0 {
			if err != nil {
				return requests.Request{}, false, err
			}
			return list[i], true, nil
		}
	}
	if v.group == nil {
		return requests.Request{}, false, nil
	}
	list, err := b.c.Store.Requests(ctx, v.chat, 0)
	i := slices.IndexFunc(list, with)
	if err != nil || i < 0 || !b.groupAdmin(ctx, v) {
		return requests.Request{}, false, err
	}
	return list[i], true, nil
}

// removeRequest removes a request the visit may remove.
func (b *Bot) removeRequest(ctx context.Context, v visit, id int64) error {
	r, ok, err := b.ownRequest(ctx, v, id)
	if err != nil {
		return err
	}
	if !ok {
		return store.ErrNotFound
	}
	return b.c.Store.DeleteRequest(ctx, r.Chat, r.User, r.ID)
}
