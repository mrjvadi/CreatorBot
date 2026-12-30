package bot

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/calls"
	"github.com/mrjvadi/nilagent/internal/learned"
	"github.com/mrjvadi/nilagent/internal/profile"
	"github.com/mrjvadi/nilagent/internal/requests"
	"github.com/mrjvadi/nilagent/internal/settings"
)

// namesIn are what the agent answers to where the visit is.
func namesIn(v visit) []string {
	var group settings.Group
	if v.group != nil {
		group = v.group.Settings
	}
	return names(v.set, group)
}

// memorable is a message the memory may be asked about: the person's own words,
// alone or in reply to the agent.
func memorable(v visit, r request) bool {
	return v.set.Features.LearnedAnswers && (r.own || r.replyToMe) && r.document == nil && r.media == nil && r.voice == "" &&
		(r.quoted == "" || r.replyToMe)
}

func (b *Bot) who(v visit) learned.Who { return learned.Who{Chat: v.chat, User: v.user.ID} }

// manner is what the model is told about character and rudeness.
func (b *Bot) manner(v visit) string {
	return learned.Manner(v.set.Persona.Rudeness, b.talker.Level(b.who(v), b.c.Now()))
}

// recall answers a message from memory, without the model. When it does not, it
// returns the request with what the memory knows of it.
func (b *Bot) recall(ctx context.Context, v visit, r request) (bool, request, error) {
	if len(profile.Direct(r.text)) > 0 {
		return false, r, nil
	}
	if !r.own && !r.replyToMe || r.document != nil || r.media != nil {
		return false, r, nil
	}
	set, err := b.standing(ctx, v)
	if err != nil {
		return false, r, err
	}
	words := calls.Without(r.text, namesIn(v))
	if _, r.fires = set.Fire(requests.Message{Text: words, ReplyToMe: r.replyToMe}); r.fires {
		return false, r, nil
	}
	if done, err := b.guard(ctx, v, r, words); done || err != nil {
		return done, r, err
	}
	// A wish for later, a way of answering asked for now, or trouble: the model.
	if !memorable(v, r) || requests.Lasting(r.text) || learned.Distress(r.text) {
		return false, r, nil
	}
	return b.answerKnown(ctx, v, r, set)
}

// answerKnown looks the message up and answers it when what was learned fits.
func (b *Bot) answerKnown(ctx context.Context, v visit, r request, set requests.Set) (bool, request, error) {
	key := learned.Key(r.text, namesIn(v))
	if key == "" {
		return false, r, nil
	}
	e, phrase, ok, err := b.find(ctx, v, set, key)
	if err != nil || !ok {
		return false, r, err
	}
	if e.Class != learned.Talk {
		r.known, r.tool, r.args = true, e.Data.Tool, e.Data.Args
		return false, r, nil
	}
	// A word that can answer a question is the model's when one was just asked.
	if e.Data.Reply && b.asked(ctx, v) {
		return false, r, nil
	}
	return true, r, b.fromMemory(ctx, v, r, set, e, phrase)
}

// guard is what code decides before anything: an administrator's command about
// somebody, and known ways of asking for secrets.
func (b *Bot) guard(ctx context.Context, v visit, r request, words string) (bool, error) {
	if command := learned.CommandIn(words); command != learned.NoCommand && v.group != nil && r.about != 0 && b.groupAdmin(ctx, v) {
		target := learned.Who{Chat: v.chat, User: r.about}
		if command == learned.Leave {
			b.talker.LeaveAlone(target, b.c.Now())
			return true, b.line(ctx, v, v.words.T("learned.left"))
		}
		b.talker.Forgive(target, b.c.Now())
		return true, b.line(ctx, v, v.words.T("learned.forgiven"))
	}
	return false, nil
}

func (b *Bot) refuseProbe(ctx context.Context, v visit, r request) error {
	if err := b.c.Store.CountProbe(ctx, b.today()); err != nil {
		b.c.Log.Warn("usage", "err", err)
	}
	if !b.talker.Probed(b.who(v), b.c.Now()) {
		return nil
	}
	return b.fixed(ctx, v, r, v.words.T("answer.rules"))
}

// asked reports whether the agent's last words to the person were a question.
func (b *Bot) asked(ctx context.Context, v visit) bool {
	_, turns, err := b.c.Store.History(ctx, v.talk())
	if err != nil || len(turns) == 0 {
		return false
	}
	last := strings.TrimRight(turns[len(turns)-1].Content, " \n*_`)»\"")
	return strings.HasSuffix(last, "?") || strings.HasSuffix(last, "؟")
}

// find looks a message up: as it is said, then worded almost like it.
func (b *Bot) find(ctx context.Context, v visit, set requests.Set, key string) (learned.Entry, string, bool, error) {
	custom, _ := styleOf(v, set)
	styles := []string{custom, custom + "|" + v.set.Persona.Rudeness}
	spellings := []string{key, learned.Signature(key), learned.Hashed(key)}
	e, phrase, ok, err := b.c.Store.Recall(ctx, spellings, styles, b.c.Now())
	if err != nil || ok {
		return e, phrase, ok, err
	}
	return b.c.Store.Near(ctx, learned.Signature(key), styles)
}

// fromMemory says what was learned, at its own pace for one who floods.
func (b *Bot) fromMemory(ctx context.Context, v visit, r request, set requests.Set, e learned.Entry, phrase string) error {
	now, who := b.c.Now(), b.who(v)
	if answered, notice := b.talker.Flood(who, now); !answered {
		if notice {
			return b.line(ctx, v, v.words.T("learned.flood"))
		}
		return nil
	}
	said := b.talker.Answer(learned.Ask{Who: who, Entry: e, Manner: v.set.Persona.Rudeness, Name: calledAs(set), Now: now})
	if err := b.c.Store.Used(ctx, e.ID, phrase, now); err != nil {
		return err
	}
	if err := b.c.Store.CountAnswered(ctx, b.today()); err != nil {
		return err
	}
	if said.Text == "" || !learned.Screen(strings.ReplaceAll(said.Text, "@", "")) {
		return b.record(ctx, v, r, "", "learned")
	}
	if said.More {
		b.more(ctx, v, e, r.text)
	}
	return b.fixed(ctx, v, r, said.Text, "learned")
}

// calledAs is the name the person asked to be called, with what comes before it
// in a sentence.
func calledAs(set requests.Set) string {
	name := set.Effect().Name
	if name == "" {
		return ""
	}
	if first, _ := utf8.DecodeRuneInString(name); first < utf8.RuneSelf {
		return ", " + name
	}
	return "، " + name
}

// sticker answers one from memory; one never seen is learned first.
func (b *Bot) sticker(base, ctx context.Context, v visit, m *tg.Message, r request) (bool, error) {
	if m.Sticker == nil || !v.set.Features.LearnedAnswers {
		return false, nil
	}
	r.text, r.own = strings.TrimSpace("(sticker) "+m.Sticker.Emoji), true
	fallback := ""
	if v.private {
		fallback = v.words.T("media.unsupported")
	}
	return b.wordless(base, ctx, v, r, learned.Sticker+m.Sticker.Emoji, fallback)
}

// calledOnly answers the agent's name said alone.
func (b *Bot) calledOnly(base, ctx context.Context, v visit, m *tg.Message) (bool, error) {
	text := messageText(m)
	if !v.set.Features.LearnedAnswers || learned.Key(text, namesIn(v)) != learned.NameOnly {
		return false, nil
	}
	return b.wordless(base, ctx, v, request{text: text, own: true}, learned.NameOnly, v.words.T("group.called"))
}

// wordless answers a message with no question in it: from memory, or learned
// now and then answered. fallback is said when neither works.
func (b *Bot) wordless(base, ctx context.Context, v visit, r request, key, fallback string) (bool, error) {
	set, err := b.standing(ctx, v)
	if err != nil {
		return false, err
	}
	e, phrase, ok, err := b.find(ctx, v, set, key)
	if err != nil {
		return false, err
	}
	if ok && e.Class == learned.Talk {
		return true, b.fromMemory(ctx, v, r, set, e, phrase)
	}
	say := func(ctx context.Context) error {
		if fallback == "" {
			return nil
		}
		return b.line(ctx, v, fallback)
	}
	if ok {
		return true, say(ctx)
	}
	b.lanes.add(base, v.talk(), func(ctx context.Context) {
		e, ok := b.learn1(ctx, v, set, r.text, key)
		var err error
		if ok && e.Class == learned.Talk {
			err = b.fromMemory(ctx, v, r, set, e, key)
		} else {
			err = say(ctx)
		}
		if err != nil {
			b.c.Log.Info("send", "err", err)
		}
	})
	return true, nil
}
