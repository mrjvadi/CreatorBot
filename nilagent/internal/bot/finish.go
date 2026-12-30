package bot

import (
	"context"
	"errors"
	"strings"

	"github.com/mrjvadi/nilagent/internal/agent"
	"github.com/mrjvadi/nilagent/internal/store"
)

func answerLang(v visit) string {
	own := v.person.Lang
	if v.group != nil {
		own = "" // a group speaks its own way, not one member's private choice
	}
	for _, code := range []string{own, v.set.Persona.Language} {
		if code == "fa" || code == "en" {
			return code
		}
	}
	return ""
}

func (b *Bot) keep(ctx context.Context, talk store.Talk, question string, res agent.Result) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	links := []string{}
	for _, s := range res.Sources {
		links = append(links, s.URL)
	}
	return b.c.Store.AddExchange(ctx, talk, question, strings.TrimSpace(res.Text+"\n"+res.More), links, b.c.Now())
}

// finish records the run and tells the person how it ended.
func (b *Bot) finish(after, ctx context.Context, v visit, r request, msg int64, run store.Run, res agent.Result, err error) {
	run.Took = b.c.Now().Sub(run.Started)
	run.Steps, run.Tools, run.Tokens = res.Steps, res.Tools, res.Tokens
	var words string
	switch {
	case errors.Is(context.Cause(ctx), errStopped):
		run.Outcome, words = store.Stopped, "run.stopped"
	case err != nil:
		run.Outcome, run.Error, words = store.Failed, class(err), failure(err)
	}
	if rerr := b.c.Store.AddRun(after, run); rerr != nil {
		b.c.Log.Warn("run not recorded", "err", rerr)
	}
	switch {
	case run.Outcome == store.Failed && spent(err):
		b.outOfCapacity(after, v, r, msg)
	case run.Outcome == store.OK:
		b.quiet.reset()
		if len(res.Out.Wishes) > 0 {
			// The bot's own lines with their buttons take the model's place.
			b.modelWishes(after, v, msg, res.Out.Wishes)
		} else {
			b.deliver(after, v, msg, res)
		}
		b.learn(after, v, r)
		b.ask(after, v, confirmable(v, res.Pending), r.media)
		b.startJobs(ctx, v, moves(res.Out.Jobs))
	case run.Outcome == store.Stopped:
		b.offerRetry(after, v, r, msg, words)
	case ctx.Err() == nil:
		b.c.Log.Warn("run failed", "class", run.Error)
		b.offerRetry(after, v, r, msg, words)
	}
	// What was stored is said, however the run ended.
	b.acknowledge(after, v, r.standing, res.Out.Kept)
}
