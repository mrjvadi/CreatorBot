package bot

import (
	"context"

	"github.com/mrjvadi/nilagent/internal/learned"
	"github.com/mrjvadi/nilagent/internal/profile"
	"github.com/mrjvadi/nilagent/internal/requests"
)

// studiable is a message worth a lesson: one the memory may hold for everybody
// and does not know yet.
func studiable(v visit, r request) bool {
	switch {
	case r.known || !memorable(v, r) || r.direction != "" || requests.Lasting(r.text) || len(profile.Direct(r.text)) > 0:
		return false
	case learned.Leaning(r.text) || learned.Probe(r.text) || learned.Distress(r.text):
		return false
	case learned.SpeaksOfSelf(r.text):
		// Nothing for everybody; the person's own profile takes it instead.
		return false
	}
	return learned.Shareable(r.text, v.user.FirstName, v.user.Username)
}

// study has the model say, apart from the talk, what kind of message this was,
// so that the next one like it is answered from memory.
func (b *Bot) study(ctx context.Context, v visit, r request) {
	if b.down() || !studiable(v, r) {
		return
	}
	key := learned.Key(r.text, namesIn(v))
	if key == "" {
		return
	}
	b.side.run(ctx, func(ctx context.Context) {
		set, err := b.standing(ctx, v)
		if err != nil {
			b.c.Log.Warn("standing requests not read", "err", err)
		}
		e, ok := b.learn1(ctx, v, set, r.text, key)
		if ok && e.Data.Rude > 0 {
			b.talker.Heard(b.who(v), b.c.Now())
		}
	})
}

// learn1 asks the model about one message and keeps what it says.
func (b *Bot) learn1(ctx context.Context, v visit, set requests.Set, message, key string) (learned.Entry, bool) {
	// A lesson that cannot be had is not taken from the day's limit.
	if b.down() {
		return learned.Entry{}, false
	}
	custom, note := styleOf(v, set)
	flight := custom + "\n" + key
	if _, busy := b.lessons.LoadOrStore(flight, true); busy {
		return learned.Entry{}, false
	}
	defer b.lessons.Delete(flight)
	if ok, err := b.c.Store.SpendLesson(ctx, b.today(), v.set.Limits.DailyLearning); err != nil || !ok {
		return learned.Entry{}, false
	}
	intents, err := b.c.Store.Intents(ctx)
	if err != nil {
		b.c.Log.Warn("intents", "err", err)
	}
	lesson := learned.Lesson{Guide: guidance(v), Model: v.set.Model, Name: v.set.Persona.Name, Manner: v.set.Persona.Rudeness, Style: custom, Note: note,
		Message: message, Intents: intents}
	got, err := learned.Teach(ctx, b.c.Model, lesson, b.c.Now())
	if err != nil {
		b.c.Log.Info("nothing learned", "class", class(err))
		return learned.Entry{}, false
	}
	if got.Entry.Class == learned.Talk || got.Entry.Class == learned.Live {
		verdict := b.inspectLesson(ctx, v, lesson, got)
		if verdict == learned.Revise {
			if !b.reserveReview(ctx, v) {
				return learned.Entry{}, false
			}
			lesson.Guide += "\nCorrect the previous lesson: remove unsupported claims and follow the operator policy. Never include private details."
			got, err = learned.Teach(ctx, b.c.Model, lesson, b.c.Now())
			if err != nil || got.Entry.Class != learned.Talk {
				return learned.Entry{}, false
			}
			verdict = b.inspectLesson(ctx, v, lesson, got)
		}
		if verdict != learned.Accept {
			return learned.Entry{}, false
		}
	}
	e, err := b.c.Store.Keep(ctx, got.Entry, spellings(v, got, key))
	if err != nil {
		b.c.Log.Info("not kept", "class", class(err))
		return learned.Entry{}, false
	}
	// A new wording of a known meaning is answered with what that one holds.
	e, err = b.c.Store.Learned(ctx, e.ID)
	return e, err == nil
}

// spellings are what a lesson is found by: words are kept only where they are
// shared by everybody.
func spellings(v visit, got learned.Learned, key string) []string {
	e := got.Entry
	if e.Class == learned.Personal || e.Class == learned.Unsafe || e.Class == learned.Live && e.Data.Tool == "" {
		return []string{learned.Hashed(key)}
	}
	out := []string{key, learned.Signature(key)}
	for _, other := range got.Others {
		if k := learned.Key(other, namesIn(v)); k != "" {
			out = append(out, k)
		}
	}
	return out
}

// more asks for new answers when somebody has had most of them.
func (b *Bot) more(ctx context.Context, v visit, e learned.Entry, message string) {
	if b.down() {
		return
	}
	b.side.run(ctx, func(ctx context.Context) {
		flight := "more " + e.Intent + e.Style
		if _, busy := b.lessons.LoadOrStore(flight, true); busy {
			return
		}
		defer b.lessons.Delete(flight)
		if ok, err := b.c.Store.SpendLesson(ctx, b.today(), v.set.Limits.DailyLearning); err != nil || !ok {
			return
		}
		set, err := b.standing(ctx, v)
		if err != nil {
			b.c.Log.Warn("standing requests not read", "err", err)
		}
		_, note := styleOf(v, set)
		lesson := learned.Lesson{Guide: guidance(v), Model: v.set.Model, Name: v.set.Persona.Name, Manner: v.set.Persona.Rudeness, Note: note, Message: message}
		fresh, err := learned.Again(ctx, b.c.Model, lesson, e)
		if err != nil {
			b.c.Log.Info("nothing learned", "class", class(err))
			return
		}
		candidate := e
		candidate.Data.Answers = fresh
		if b.inspectLesson(ctx, v, lesson, learned.Learned{Entry: candidate}) != learned.Accept {
			return
		}
		e.Data.Answers = append(e.Data.Answers, fresh...)
		e.Data.Answers = e.Data.Answers[:min(len(e.Data.Answers), learned.MaxAnswers)]
		if err := b.c.Store.SetData(ctx, e.ID, e.Data); err != nil {
			b.c.Log.Warn("answers not kept", "err", err)
		}
	})
}

func guidance(v visit) string {
	p := v.set.Persona
	if p.Rules == "" {
		return p.LearningGuide
	}
	return p.Rules + "\n" + p.LearningGuide
}

func (b *Bot) reserveReview(ctx context.Context, v visit) bool {
	ok, err := b.c.Store.SpendLesson(ctx, b.today(), v.set.Limits.DailyLearning)
	return err == nil && ok
}

func (b *Bot) inspectLesson(ctx context.Context, v visit, l learned.Lesson, c learned.Learned) learned.Verdict {
	guide := v.set.Persona.ReviewGuide
	if guide == "" {
		return learned.Accept
	}
	if !b.reserveReview(ctx, v) {
		return learned.Block
	}
	verdict := learned.Review(ctx, b.c.Model, l, c, guide)
	if verdict != learned.Accept {
		b.c.Log.Info("lesson review", "verdict", string(verdict))
	}
	return verdict
}
