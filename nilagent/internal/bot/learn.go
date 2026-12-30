package bot

import (
	"context"
	"unicode/utf8"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"

	"github.com/mrjvadi/nilagent/internal/learned"
	"github.com/mrjvadi/nilagent/internal/llm"
	"github.com/mrjvadi/nilagent/internal/profile"
)

// Words shorter than this hold no fact worth a model call.
const minToLearn = 8

// tellsOfThemself is a message with something to learn about its writer: their
// own words about themself, in their own chat, with learning on.
func tellsOfThemself(v visit, r request) bool {
	return v.private && v.set.Features.LearnProfile && v.person.Learning && r.own &&
		utf8.RuneCountInString(r.text) >= minToLearn && (learned.SpeaksOfSelf(r.text) || len(profile.Direct(r.text)) > 0)
}

// learn takes what may be kept about the person from an answered question: only
// from their own words in their own chat.
func (b *Bot) learn(ctx context.Context, v visit, r request) {
	if tellsOfThemself(v, r) && len(profile.Direct(r.text)) == 0 && !b.down() {
		text, generation := r.text, b.side.generation(v.user.ID)
		b.side.run(ctx, func(ctx context.Context) { b.learnPerson(ctx, v, text, generation) })
	}
}

func (b *Bot) learnPerson(ctx context.Context, v visit, text string, generation int) {
	facts := profile.Direct(text)
	if len(facts) == 0 {
		a, err := b.c.Model.Complete(ctx, llm.Request{Model: v.set.Model, Messages: []aiv1.Message{
			{Role: "system", Content: profile.Prompt}, {Role: "user", Content: text}}})
		if err != nil {
			b.c.Log.Info("nothing learned", "class", class(err))
			return
		}
		facts, err = profile.Parse(a.Text, text)
		if err != nil {
			return
		}
	}
	if b.side.generation(v.user.ID) != generation {
		return
	}
	kept := false
	for _, f := range facts {
		if b.c.Leaks.Leaks(f.Value) {
			continue
		}
		if err := b.c.Store.Learn(ctx, v.user.ID, f, b.c.Now()); err != nil {
			b.c.Log.Warn("learn", "err", err)
			return
		}
		kept = true
	}
	if !kept {
		return
	}
	// The first time, the person is told and how to stop it.
	first, err := b.c.Store.TellLearning(ctx, v.user.ID)
	if err != nil {
		b.c.Log.Warn("learn", "err", err)
		return
	}
	if first {
		b.tell(ctx, v.chat, v.words.T("learn.told"))
	}
}
