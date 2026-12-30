package bot

import (
	"context"

	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/learned"
	"github.com/mrjvadi/nilagent/internal/profile"
	"github.com/mrjvadi/nilagent/internal/tools"
)

// submit counts the message against the day's limit and queues its answer.
// What memory, the price source or the bank can answer costs nothing of it.
func (b *Bot) submit(base, ctx context.Context, v visit, r request) error {
	// Inspect before memory, retries, attached media and standing triggers.
	if learned.Probe(r.text) {
		return b.refuseProbe(ctx, v, r)
	}
	// Explicit preferences cost no model call, including when an answer is cached.
	if tellsOfThemself(v, r) && len(profile.Direct(r.text)) > 0 {
		b.learnPerson(ctx, v, r.text, b.side.generation(v.user.ID))
	}
	done, r, err := b.free(ctx, v, r)
	if done || err != nil {
		return err
	}
	if b.down() && !r.fires {
		b.outOfCapacity(ctx, v, r, 0)
		return nil
	}
	ok, err := b.spend(ctx, v)
	if err != nil || !ok {
		return err
	}
	done, r, err = b.obey(ctx, v, r)
	if err != nil || done {
		return err
	}
	if r.shared != nil && !b.flights.join(r.shared.key, b.follower(base, v, r)) {
		return nil
	}
	return b.enqueue(base, ctx, v, r)
}

// free answers what needs no model: from memory, from the price source or from
// the bank. It notes on the request the shared question it is.
func (b *Bot) free(ctx context.Context, v visit, r request) (bool, request, error) {
	if !r.fresh {
		done, next, err := b.recall(ctx, v, r)
		if done || err != nil {
			return true, next, err
		}
		r = next
		if b.sayPrice(ctx, v, r) {
			return true, r, nil
		}
	}
	if r.shared = b.eligible(ctx, v, r); r.shared == nil {
		return false, r, nil
	}
	e := b.lookup(ctx, v, r.shared)
	switch {
	case e != nil && !r.fresh:
		b.give(ctx, v, r, r.edit, *e)
		return true, r, nil
	case e != nil:
		// Run anew: the new reading takes the old one's place.
		r.shared.earlier, r.shared.unsure = e, nil
	}
	return false, r, nil
}

// follower is what happens to one who asked a question already being answered:
// the answer when it was kept, else a run of their own.
func (b *Bot) follower(base context.Context, v visit, r request) func(context.Context, *bank.Entry) {
	return func(ctx context.Context, e *bank.Entry) {
		if e != nil {
			b.give(ctx, v, r, r.edit, *e)
			return
		}
		r.shared = nil
		if err := b.enqueue(base, ctx, v, r); err != nil {
			b.c.Log.Info("send", "err", err)
		}
	}
}

func (b *Bot) enqueue(base, ctx context.Context, v visit, r request) error {
	if !b.lanes.add(base, v.talk(), func(ctx context.Context) { b.answer(ctx, v, r) }) {
		b.landed(ctx, r, nil)
		return b.line(ctx, v, v.words.T("run.busy"))
	}
	return nil
}

// landed tells who waits for a shared run how it ended.
func (b *Bot) landed(ctx context.Context, r request, e *bank.Entry) {
	if r.shared != nil {
		b.flights.done(context.WithoutCancel(ctx), r.shared.key, e)
	}
}

func (b *Bot) retry(base, ctx context.Context, v visit) error {
	talk := v.talk()
	failed := b.memo.get(talk, b.c.Now()).failed
	if failed == nil {
		return b.line(ctx, v, v.words.T("run.expired"))
	}
	// Two presses ask once.
	b.memo.change(talk, b.c.Now(), func(k *kept) { k.failed = nil })
	if v.private {
		// Who presses the button waits for an answer, also when it is still no.
		b.quiet.forget(v.chat)
	}
	return b.submit(base, ctx, v, *failed)
}

// prepare reads what a run needs: the words of a voice message, the file and
// the standing requests. ok is false when the person was told it cannot.
func (b *Bot) prepare(ctx, after context.Context, v visit, r request) (request, *tools.File, bool) {
	if r.voice != "" {
		var err error
		if r, err = b.hear(ctx, r); err != nil && ctx.Err() == nil {
			b.c.Log.Info("voice", "err", err)
			b.tell(after, v.chat, v.words.T("voice.failed"))
			return r, nil, false
		}
	}
	file, err := b.file(ctx, v.talk(), r)
	if err != nil && ctx.Err() == nil {
		b.tell(after, v.chat, v.words.T(fileError(err)))
		return r, nil, false
	}
	if r.standing, err = b.standing(ctx, v); err != nil && ctx.Err() == nil {
		b.c.Log.Warn("standing requests not read", "err", err)
	}
	return r, file, true
}
