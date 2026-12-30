package bot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/tools"
)

// A change the model asked for after reading other people's text waits here for
// the person's own button, for an hour.
const confirmFor = time.Hour

type waitingAction struct {
	user, chat int64
	action     tools.Action
	media      *media
	at         time.Time
}

type confirms struct {
	mu sync.Mutex
	m  map[string]waitingAction
}

func newConfirms() *confirms { return &confirms{m: map[string]waitingAction{}} }

func (c *confirms) put(w waitingAction) string {
	n := make([]byte, 8)
	_, _ = rand.Read(n) // never fails
	token := hex.EncodeToString(n)
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.m {
		if w.at.Sub(v.at) > confirmFor || len(c.m) > 500 {
			delete(c.m, k)
		}
	}
	c.m[token] = w
	return token
}

// take gives the action to its own person, once.
func (c *confirms) take(token string, user int64, now time.Time) (waitingAction, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	w, ok := c.m[token]
	if !ok || w.user != user || now.Sub(w.at) > confirmFor {
		return waitingAction{}, false
	}
	delete(c.m, token)
	return w, true
}

// ask shows one button row for each change waiting.
func (b *Bot) ask(ctx context.Context, v visit, list []tools.Action, file *media) {
	for _, a := range list {
		token := b.confirms.put(waitingAction{user: v.user.ID, chat: v.chat, action: a, media: file, at: b.c.Now()})
		what := a.Text
		if a.Kind == "remind" {
			what = a.Due.In(b.c.Zone).Format("2006-01-02 15:04") + " · " + a.Text
		}
		if a.Request != nil {
			what = describe(v, *a.Request)
		}
		text := v.words.T("confirm."+a.Kind, lang.V{"what": what, "id": a.ID})
		kb := botkit.NewKb().Pack(botkit.BtnPrimary(v.words.T("confirm.yes"), "ok:"+token), botkit.Btn(v.words.T("confirm.no"), "no:"+token))
		if _, err := b.sendReply(ctx, v, escape(text), b.keys(ctx, v, "confirm", kb)); err != nil {
			b.c.Log.Info("send", "err", err)
		}
	}
}

// confirmed does the change the person agreed to.
func (b *Bot) confirmed(ctx context.Context, v visit, edit int64, token string, yes bool) error {
	w, ok := b.confirms.take(token, v.user.ID, b.c.Now())
	if !ok {
		return b.show(ctx, v.chat, edit, escape(v.words.T("run.expired")), nil)
	}
	if !yes {
		return b.show(ctx, v.chat, edit, escape(v.words.T("confirm.dropped")), nil)
	}
	if m, ok := fileJob(w); ok {
		err := b.show(ctx, v.chat, edit, escape(v.words.T("confirm.started")), nil)
		b.startJobs(ctx, v, []move{m})
		return err
	}
	err := b.apply(ctx, v, w)
	key := "confirm.done"
	switch {
	case errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrFull):
		key = "confirm.failed"
	case err != nil:
		return err
	}
	return b.show(ctx, v.chat, edit, escape(v.words.T(key)), nil)
}

// fileJob is the job a confirmed action starts.
func fileJob(w waitingAction) (move, bool) {
	switch a := w.action; a.Kind {
	case "fetch", "link":
		return move{Job: tools.Job{Kind: a.Kind, URL: a.Text, As: a.As}}, true
	case "upload":
		return move{Job: tools.Job{Kind: a.Kind}, media: w.media}, true
	}
	return move{}, false
}

func (b *Bot) apply(ctx context.Context, v visit, w waitingAction) error {
	a, now := w.action, b.c.Now()
	f := v.set.Features
	switch {
	case a.Kind == "remember" && f.Memory:
		_, err := b.c.Store.Remember(ctx, w.user, a.Text, now)
		return err
	case a.Kind == "forget" && f.Memory && a.ID > 0:
		return b.c.Store.ForgetMemory(ctx, w.user, a.ID)
	case a.Kind == "remind" && f.Reminders:
		_, err := b.c.Store.AddReminder(ctx, store.Reminder{User: w.user, Chat: w.chat, Content: a.Text, Due: a.Due}, now)
		return err
	case a.Kind == "cancel" && f.Reminders:
		return b.c.Store.CancelReminder(ctx, w.user, a.ID)
	case a.Kind == "unlink" && b.c.Links != nil && a.ID > 0:
		return b.c.Links.Delete(ctx, w.user, a.ID)
	}
	return b.applyRequest(ctx, v, a)
}

// applyRequest does a confirmed change of a standing request, if the person may
// still make it.
func (b *Bot) applyRequest(ctx context.Context, v visit, a tools.Action) error {
	switch {
	case a.Kind == "request" && a.Request != nil && b.mayKeep(ctx, v, *a.Request):
		_, err := b.c.Store.KeepRequest(ctx, *a.Request, a.ID)
		return err
	case a.Kind == "unrequest" && a.ID > 0:
		return b.removeRequest(ctx, v, a.ID)
	}
	return store.ErrNotFound
}
