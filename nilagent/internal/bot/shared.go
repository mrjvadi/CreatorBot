package bot

import (
	"context"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/mrjvadi/nilagent/internal/agent"
	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/learned"
	"github.com/mrjvadi/nilagent/internal/profile"
	"github.com/mrjvadi/nilagent/internal/requests"
	"github.com/mrjvadi/nilagent/internal/shape"
	"github.com/mrjvadi/nilagent/internal/tools"
)

// sharedAsk is a question whose answer may be everybody's.
type sharedAsk struct {
	key, question, lang string
	// news is the forwarded or quoted text the question is about.
	news string
	// unsure are entries the model is asked about; earlier is an older or
	// related answer a new run starts from.
	unsure  []bank.Entry
	earlier *bank.Entry
}

const (
	// newsLong is how long a quoted text that was not forwarded must be to be
	// taken as news: a member's own line is nobody else's business.
	newsLong = 200
	// checkAsk is the longest question about a piece of news that only asks
	// what it is or whether it holds.
	checkAsk = 60
)

// flights are the runs that others wait for, by question.
type flights struct {
	mu sync.Mutex
	m  map[string][]func(context.Context, *bank.Entry)
}

// join is true for the first to ask; who comes later is told by follow.
func (f *flights) join(key string, follow func(context.Context, *bank.Entry)) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if list, ok := f.m[key]; ok {
		f.m[key] = append(list, follow)
		return false
	}
	if f.m == nil {
		f.m = map[string][]func(context.Context, *bank.Entry){}
	}
	f.m[key] = nil
	return true
}

func (f *flights) done(ctx context.Context, key string, e *bank.Entry) {
	f.mu.Lock()
	list := f.m[key]
	delete(f.m, key)
	f.mu.Unlock()
	for _, follow := range list {
		follow(ctx, e)
	}
}

func (b *Bot) sharing(v visit) bool {
	return b.c.Bank != nil && v.set.Features.SharedAnswers && v.set.Features.Knowledge
}

// eligible is the shared question of a message, nil when its answer depends on
// who asks or on the talk.
func (b *Bot) eligible(ctx context.Context, v visit, r request) *sharedAsk {
	if v.set.Persona.Rules != "" || !b.sharing(v) || !plainWords(r) {
		return nil
	}
	// A standing way of answering is that person's own.
	set, err := b.standing(ctx, v)
	if err != nil || set.Block("") != "" {
		return nil
	}
	sa := &sharedAsk{}
	switch {
	case r.quoted != "":
		if sa.news = askedNews(r); sa.news == "" {
			return nil
		}
		sa.question = sa.news
	case standsAlone(r):
		sa.question = strings.TrimSpace(r.text)
	default:
		return nil
	}
	sa.lang = askedLang(v, sa.question)
	sa.key = bank.Dated(bank.Key(sa.question), b.c.Now().In(b.c.Zone))
	return sa
}

// plainWords is a message of words alone, with nothing in it that only its
// writer should get an answer to.
func plainWords(r request) bool {
	if r.document != nil || r.media != nil || r.voice != "" || r.direction != "" || r.fires {
		return false
	}
	return !requests.Lasting(r.text) && !learned.Distress(r.text) && !learned.Probe(r.text) && len(profile.Direct(r.text)) == 0
}

func standsAlone(r request) bool {
	return r.own && !r.replyToMe && !learned.Leaning(r.text) && !learned.SpeaksOfSelf(r.text) && bank.Standalone(r.text)
}

// askedNews is the piece of news a forwarded or quoted message asks about.
func askedNews(r request) string {
	news := bank.News(r.quoted)
	asks := !r.own || utf8.RuneCountInString(r.text) <= checkAsk && bank.Impersonal(r.text)
	if !asks || !r.forwarded && utf8.RuneCountInString(news) < newsLong {
		return ""
	}
	return news
}

// lookup finds the entry that answers without a doubt, and notes on the ask the
// ones the model may be asked about and the related one.
func (b *Bot) lookup(ctx context.Context, v visit, sa *sharedAsk) *bank.Entry {
	list, err := b.c.Store.Candidates(ctx, sa.key, bank.Words(sa.key), sa.lang)
	if err != nil {
		b.c.Log.Warn("bank", "err", err)
		return nil
	}
	now := b.c.Now()
	for _, e := range list {
		if e.Kind == bank.KindClaim && !v.set.Features.ClaimCheck {
			continue
		}
		c, related := bank.Close(sa.key, e)
		switch {
		case c == bank.Sure && e.Fresh(now):
			return &e
		case c == bank.Unsure && e.Fresh(now) && len(sa.unsure) < 3:
			sa.unsure = append(sa.unsure, e)
		case related && sa.earlier == nil:
			sa.earlier = &e
		}
	}
	return nil
}

// decide asks the model, once, about the entries code is not sure of. The
// wording is remembered under the one it names.
func (b *Bot) decide(ctx context.Context, sa *sharedAsk) *bank.Entry {
	if len(sa.unsure) == 0 || b.down() {
		return nil
	}
	e, err := b.c.Bank.Same(ctx, sa.question, sa.unsure)
	if err != nil {
		b.c.Log.Info("bank", "class", class(err))
		return nil
	}
	if e == nil {
		return nil
	}
	if err := b.c.Store.AddWording(ctx, e.ID, sa.key); err != nil {
		b.c.Log.Warn("bank", "err", err)
	}
	return e
}

// stored is an entry as an answer.
func (b *Bot) stored(e bank.Entry) agent.Result {
	res := agent.Result{Text: e.Shown, More: e.More, Next: e.Next, Kind: e.Kind, CheckedAt: e.CheckedAt, Entry: e.ID,
		Question: e.Question, Sources: sourcesOf(e), Stored: true}
	switch {
	case res.Text != "":
	case e.Kind == bank.KindClaim:
		res.Text = b.card(e)
	default:
		res.Text = e.Answer
	}
	if e.Kind == bank.KindClaim {
		res.Checked = &e
	}
	return res
}

// give answers from an entry, into the message msg (0: a new reply).
func (b *Bot) give(ctx context.Context, v visit, r request, msg int64, e bank.Entry) {
	res := b.stored(e)
	b.deliver(ctx, v, msg, res)
	if err := b.c.Store.Hit(ctx, e.ID, b.today()); err != nil {
		b.c.Log.Warn("bank", "err", err)
	}
	if err := b.record(ctx, v, r, res.Text, "knowledge"); err != nil {
		b.c.Log.Warn("run not recorded", "err", err)
	}
}

// forEverybody is an answer that may be kept and given to others: no price,
// which code writes, and no link, handle or instruction.
func forEverybody(keep *shape.Keep, res *agent.Result) bool {
	if keep == nil || res.Text == "" || slices.Contains(res.Tools, "market_price") {
		return false
	}
	return bank.Publishable(append([]string{res.Text, res.More, keep.Topic}, keep.Keywords...)...) && bank.Publishable(res.Next...)
}

// keepShared stores the answer of a shared question for as long as it holds.
func (b *Bot) keepShared(ctx context.Context, sa *sharedAsk, keep *shape.Keep, res *agent.Result) *bank.Entry {
	if !forEverybody(keep, res) {
		return nil
	}
	reading := bank.Reading{
		Read:   len(res.Pages) > 0 || slices.ContainsFunc(res.Tools, func(t string) bool { return t == "weather" || t == "news_latest" || t == "check_claim" }),
		Failed: slices.Contains(res.Tools, "web_search") && len(res.Sources) == 0,
	}
	now := b.c.Now()
	kind, holds, ok := bank.Holds(keep.Kind, keep.Minutes, keep.Known == nil || *keep.Known, reading, sa.key, now.In(b.c.Zone))
	if !ok {
		return nil
	}
	e := entryOf(sa, keep, res, kind)
	e.LearnedAt, e.CheckedAt, e.ExpiresAt = now, now, now.Add(holds)
	e = b.merged(sa, res, e)
	if e.Locked {
		return nil
	}
	id, err := b.c.Store.SaveEntry(ctx, e)
	if err != nil {
		b.c.Log.Warn("answer not kept", "err", err)
		return nil
	}
	e.ID = id
	res.Entry, res.Kind, res.CheckedAt = id, e.Kind, now
	if err := b.c.Store.Count(ctx, b.today(), 0, 1, 0); err != nil {
		b.c.Log.Warn("bank", "err", err)
	}
	return &e
}

func entryOf(sa *sharedAsk, keep *shape.Keep, res *agent.Result, kind string) bank.Entry {
	var words []string
	for _, k := range keep.Keywords {
		if k = bank.Key(k); k != "" && len(words) < 12 {
			words = append(words, k)
		}
	}
	e := bank.Entry{Kind: kind, Subject: clipRunes(keep.Topic, 100), Topic: clipRunes(keep.Topic, 200), Keywords: words,
		Question: sa.question, Key: sa.key, Lang: sa.lang, Answer: res.Text, More: res.More, Next: res.Next[:min(len(res.Next), maxNext)]}
	for _, s := range res.Sources {
		e.Sources = append(e.Sources, bank.Source{URL: s.URL, Title: s.Title})
	}
	return e
}

// merged writes a new reading into the entry it belongs to: a checked claim, or
// the earlier answer about the same story.
func (b *Bot) merged(sa *sharedAsk, res *agent.Result, e bank.Entry) bank.Entry {
	switch {
	case res.Checked != nil && res.Checked.ID != 0:
		claim := *res.Checked
		claim.Shown, claim.More, claim.Next, claim.Topic, claim.Keywords = e.Answer, e.More, e.Next, e.Topic, e.Keywords
		claim.Wordings = append(claim.Wordings, e.Key)
		claim.ExpiresAt = e.ExpiresAt
		return claim
	case sa.earlier != nil && (sa.news != "" || sa.earlier.Key == e.Key):
		next := sa.earlier.Update(e, b.c.Now())
		next.Question, next.Key, next.Wordings = e.Question, e.Key, nil
		next.Locked = sa.earlier.Locked
		return next
	}
	return e
}

// earlierBlock hands a new run what an older answer about the same story said
// and the pages it read, by number.
func (b *Bot) earlierBlock(s *tools.Session, sa *sharedAsk) string {
	if sa.earlier == nil {
		return ""
	}
	pages := s.Offer(sourcesOf(*sa.earlier))
	text := sa.earlier.Answer
	if pages != "" {
		text += "\nPages it used (open by number):\n" + pages
	}
	when := b.c.Words.Printer("en").Date(sa.earlier.CheckedAt.In(b.c.Zone))
	return "\n\n" + s.Fence("an earlier answer about this story, checked "+when+", maybe outdated", text)
}
