package bot

import (
	"cmp"
	"context"
	"strings"
	"time"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/agent"
	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/profile"
	"github.com/mrjvadi/nilagent/internal/providers"
	"github.com/mrjvadi/nilagent/internal/shape"
	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/tools"
)

// answer makes and delivers one answer. ctx ends when the person stops it or
// the service shuts down.
func (b *Bot) answer(ctx context.Context, v visit, r request) {
	started := b.c.Now()
	run := store.Run{User: v.user.ID, Chat: v.runChat(), Started: started, Outcome: store.OK}
	// What happened is recorded and told even when ctx was cancelled.
	after, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if ctx.Err() != nil {
		b.finish(after, ctx, v, r, 0, run, agent.Result{}, ctx.Err())
		return
	}
	if r.shared != nil {
		if e := b.decide(ctx, r.shared); e != nil {
			b.give(after, v, r, r.edit, *e)
			b.landed(after, r, e)
			return
		}
	}
	r, file, ok := b.prepare(ctx, after, v, r)
	if !ok {
		return
	}
	v = adjusted(v, r.standing.Effect())
	var p *progress
	msg := r.edit
	if msg == 0 {
		p = b.progress(ctx, v)
	}
	res, keep, err := b.think(ctx, v, r, file, p)
	if p != nil {
		msg = p.end()
	}
	var kept *bank.Entry
	// Who waits for this run hears how it ended, whatever happens here.
	defer func() { b.landed(after, r, kept) }()
	if err == nil && ctx.Err() == nil && r.shared != nil {
		kept = b.keepShared(after, r.shared, keep, &res)
	}
	b.finish(after, ctx, v, r, msg, run, res, err)
}

// think builds the prompt and runs the agent. keep is what the model said
// about keeping the answer.
func (b *Bot) think(ctx context.Context, v visit, r request, file *tools.File, p *progress) (agent.Result, *shape.Keep, error) {
	if res, ok := b.sum(v, r); ok {
		res, err := b.settle(ctx, v, r, nil, res)
		return res, nil, err
	}
	brief := b.brief
	if r.shared != nil {
		brief = b.sharedBrief
	}
	in, err := brief(ctx, v, r, file)
	if err != nil {
		return agent.Result{Tokens: in.tokens}, nil, err
	}
	task := agent.Task{Model: v.set.Model, Session: in.session, MaxSteps: v.set.Limits.MaxSteps, Messages: in.messages,
		Progress: func(s agent.Step) {
			if p != nil {
				p.step(ctx, s)
			}
		}}
	res, err := agent.Run(ctx, b.c.Model, quick(ctx, v, r, in.session, task))
	res.Tokens += in.tokens
	if err != nil {
		return res, nil, err
	}
	res.Question, res.News = r.text, ""
	if sa := r.shared; sa != nil {
		res.Question, res.News = sa.question, sa.news
	}
	keep := shaped(v, r, &res)
	if keep != nil && r.shared != nil {
		res.Kind, res.CheckedAt = keep.Kind, b.c.Now()
	}
	honest(v, r, &res, b.c.Now().In(b.c.Zone))
	// A shared question has its own way of being remembered.
	if agent.ExposesPolicy(res.Text+"\n"+res.More, v.set.Persona.Rules) || b.c.Leaks.Leaks(res.Text+"\n"+res.More) {
		keep = nil
	} else if r.shared == nil {
		b.study(ctx, v, r)
	}
	res, err = b.settle(ctx, v, r, in.session, res)
	return res, keep, err
}

// prepared is what a run starts from.
type prepared struct {
	messages []aiv1.Message
	session  *tools.Session
	tokens   int64
}

// brief is a run made with the talk and with what is known about the person.
func (b *Bot) brief(ctx context.Context, v visit, r request, file *tools.File) (prepared, error) {
	talk := v.talk()
	summary, turns, err := b.c.Store.History(ctx, talk)
	if err != nil {
		return prepared{}, err
	}
	folded := agent.Fold(ctx, b.c.Model, v.set.Model, summary, turns)
	in := prepared{tokens: folded.Tokens}
	if folded.Upto > 0 {
		if err := b.c.Store.Fold(ctx, talk, folded.Summary, folded.Upto, b.c.Now()); err != nil {
			return in, err
		}
	}
	memories, err := b.memories(ctx, v)
	if err != nil {
		return in, err
	}
	facts, err := b.facts(ctx, v)
	if err != nil {
		return in, err
	}
	in.session = b.session(ctx, v, r, file, folded.Turns)
	effect := r.standing.Effect()
	// Explicit chat settings and standing requests outrank learned defaults.
	length, language := cmp.Or(effect.Length, lengthFor(v)), cmp.Or(effect.Language, answerLang(v))
	if v.private && v.group == nil {
		for _, fact := range facts {
			if fact.Kind == profile.Language && (fact.Value == "fa" || fact.Value == "en") && language == "" {
				language = fact.Value
			}
			if fact.Kind == profile.Style && (fact.Value == "short" || fact.Value == "long") && (length == "" || length == "auto") {
				length = fact.Value
			}
		}
	}
	system := agent.System(agent.Brief{Persona: v.set.Persona, Now: b.c.Now(), Zone: b.c.Zone, Memories: memories, Facts: facts,
		Summary: folded.Summary, Question: r.text, Length: length, Lang: language,
		Group: groupBrief(v), Requests: r.standing.Block(r.direction), Manner: b.manner(v)})
	in.messages = agent.Conversation(system, folded.Turns, withOthers(in.session, asked(r), r))
	return in, nil
}

// sharedBrief is a run whose answer may be given to everybody: nothing of the
// person, of the talk or of the group goes into it, and no tool reads any.
func (b *Bot) sharedBrief(ctx context.Context, v visit, r request, _ *tools.File) (prepared, error) {
	sa := r.shared
	persona := v.set.Persona
	if v.group != nil {
		persona.Character = ""
	}
	nobody := v
	nobody.group, nobody.private, nobody.chat = nil, false, 0
	nobody.user = tg.User{}
	alone := request{text: r.text, own: r.own, quoted: sa.news}
	in := prepared{session: b.session(ctx, nobody, alone, nil, nil)}
	system := agent.System(agent.Brief{Persona: persona, Now: b.c.Now(), Zone: b.c.Zone, Lang: sa.lang, Share: true})
	text := r.text
	if sa.news != "" && !r.own {
		text = replyTask
	}
	question := withOthers(in.session, text, request{quoted: sa.news}) + b.earlierBlock(in.session, sa)
	in.messages = agent.Conversation(system, nil, question)
	return in, nil
}

// asked is the question as the model reads it, with what came attached.
func asked(r request) string {
	switch {
	case r.document != nil:
		return r.text + "\n[attached file: " + r.document.FileName + "]"
	case r.media != nil:
		return r.text + "\n[attached file, not readable, a link can be made of it: " + r.media.name + "]"
	}
	return r.text
}

// settle checks an answer on its way out and keeps the exchange. session is
// nil for an answer the bank gave.
func (b *Bot) settle(ctx context.Context, v visit, r request, session *tools.Session, res agent.Result) (agent.Result, error) {
	question := asked(r)
	if session != nil {
		res.Text, res.More = session.Links(res.Text), session.Links(res.More)
	}
	switch {
	case b.c.Leaks.Leaks(res.Text + "\n" + res.More):
		b.c.Log.Error("an answer carrying a secret was withheld")
		res.Text, res.Sources, res.Photos, res.Checked = v.words.T("answer.withheld"), nil, nil, nil
		res.More, res.Next, res.Kind = "", nil, ""
		res.Out = tools.Outputs{Kept: res.Out.Kept}
	case agent.ExposesPolicy(res.Text+"\n"+res.More, v.set.Persona.Rules):
		res.Text, res.Sources, res.Photos, res.Checked = v.words.T("answer.rules"), nil, nil, nil
		res.More, res.Next, res.Kind = "", nil, ""
		res.Out = tools.Outputs{Kept: res.Out.Kept}
	}
	if r.quoted != "" {
		question += "\n[about a quoted message]"
	}
	return res, b.keep(ctx, v.talk(), question, res)
}

// session starts the tools of one run. The addresses that may always be opened
// are those in what was asked, quoted and answered before.
func (b *Bot) session(ctx context.Context, v visit, r request, file *tools.File, turns []store.Turn) *tools.Session {
	said := append([]string{r.text, r.quoted}, r.overheard...)
	before := ""
	for _, t := range turns {
		said = append(said, t.Sources...)
		if t.Role == "user" {
			said = append(said, t.Content)
			before = t.Content
		}
	}
	may := b.rights(v)
	who := tools.Asker{User: v.user.ID, Chat: v.chat, Private: v.private, Features: v.set.Features, Said: said, File: file,
		Lang:     askedLang(v, r.text),
		Question: r.text, Outside: r.quoted != "" || len(r.overheard) > 0,
		Before: before, MayFetch: may.fetch, MayLink: may.link, MaxMB: may.maxMB, Requests: r.standing}
	if v.group != nil {
		who.Group = v.chat
		who.MayGroup = func(ctx context.Context) bool { return b.groupAdmin(ctx, v) }
	}
	if r.own {
		who.Own = r.text
	}
	if r.media != nil {
		who.Media = &tools.Media{Name: r.media.name, Size: r.media.size}
	}
	if b.c.Providers != nil {
		who.CanDraw = v.set.Features.Image && b.c.Providers.Has(ctx, providers.Image)
		who.CanSpeak = v.set.Features.Speech && b.c.Providers.Has(ctx, providers.Speech)
	}
	return b.c.Tools.Session(who)
}

// withOthers puts what others wrote after the question, fenced as data.
func withOthers(s *tools.Session, question string, r request) string {
	if r.quoted != "" {
		question += "\n\n" + s.Fence("a quoted or forwarded message", short(r.quoted, quotedRunes))
	}
	if len(r.overheard) > 0 {
		question += "\n\n" + s.Fence("recent messages of this group", strings.Join(newest(r.overheard), "\n"))
	}
	return question
}

func lengthFor(v visit) string {
	if v.group != nil {
		return "short"
	}
	return v.person.Length
}

func groupBrief(v visit) *agent.Group {
	if v.group == nil {
		return nil
	}
	g := agent.Group{Rules: v.group.Settings.Rules, Topics: v.group.Settings.Topics}
	if v.group.Settings.Adapt {
		g.Adapted = v.group.Adapted
	}
	return &g
}

// memories are only for the person's own chat: in a group everyone would read
// an answer made from them.
func (b *Bot) memories(ctx context.Context, v visit) ([]store.Memory, error) {
	if !v.private || !v.set.Features.Memory {
		return nil, nil
	}
	return b.c.Store.Memories(ctx, v.user.ID)
}

// facts are what is known about the person, for their own chat only: an answer
// made from them in a group would show them to everyone.
func (b *Bot) facts(ctx context.Context, v visit) ([]profile.Fact, error) {
	if !v.private || !v.set.Features.LearnProfile {
		return nil, nil
	}
	return b.c.Store.Facts(ctx, v.user.ID, b.c.Now())
}
