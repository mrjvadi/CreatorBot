package bot

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit/page"

	"github.com/mrjvadi/nilagent/internal/baseprog"
	"github.com/mrjvadi/nilagent/internal/format"
	"github.com/mrjvadi/nilagent/internal/profile"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
)

const (
	briefItems  = 5
	briefTopics = 3
)

// Brief sends the daily briefs that are due, to those who asked for one. No
// model is involved: titles, publishers, times and links as the hub has them.
func (b *Bot) Brief(ctx context.Context, set settings.Settings) {
	if !set.Active || !set.Features.DailyBrief || !set.Features.News || b.c.Tools.News == nil {
		return
	}
	due, err := b.c.Store.ClaimBriefs(ctx, b.today(), b.c.Now().In(b.c.Zone).Hour(), 20)
	if err != nil {
		b.c.Log.Warn("brief", "err", err)
		return
	}
	for _, p := range due {
		if set.Access.Admits(settings.Who{Admin: b.admin(p.ID), Allowed: p.Allowed, Blocked: p.Blocked}) {
			b.briefOne(ctx, set, p)
		}
	}
}

func (b *Bot) briefOne(ctx context.Context, set settings.Settings, p store.Briefing) {
	since := b.c.Now().Add(-24 * time.Hour)
	if p.Since != nil && p.Since.After(since) {
		since = *p.Since
	}
	lang := screenLang(set, p.Person)
	var s strings.Builder
	for _, a := range b.briefNews(ctx, set, p, lang, since) {
		u, err := url.Parse(a.URL)
		if err != nil {
			continue
		}
		href := strings.ReplaceAll(format.Escape(u.String()), `"`, "%22")
		s.WriteString("\n• <a href=\"" + href + "\">" + format.Escape(format.Latin(clipRunes(a.Title, 150))) + "</a>")
		s.WriteString(" · " + format.Escape(a.Publisher) + " · " + a.At.In(b.c.Zone).Format("15:04"))
	}
	// Nothing new, nothing sent.
	if s.Len() == 0 {
		return
	}
	html := page.New("📰", b.c.Words.Printer(lang).T("brief.title")).HTML() + "\n" + s.String()
	if _, err := b.send(ctx, p.ID, html, nil); err != nil {
		b.c.Log.Info("brief not sent", "err", err)
		return
	}
	if err := b.c.Store.Briefed(ctx, p.ID, b.c.Now()); err != nil {
		b.c.Log.Warn("brief", "err", err)
	}
}

// topicsOf are the person's strongest topics, or "" for the headlines.
func (b *Bot) topicsOf(ctx context.Context, set settings.Settings, user int64) []string {
	topics := []string{}
	if set.Features.LearnProfile {
		facts, err := b.c.Store.Facts(ctx, user, b.c.Now())
		if err != nil {
			b.c.Log.Warn("brief", "err", err)
		}
		for _, f := range facts {
			if profile.Topic(f.Kind) && len(topics) < briefTopics {
				topics = append(topics, f.Value)
			}
		}
	}
	if len(topics) == 0 {
		return []string{""}
	}
	return topics
}

// briefNews is what is new about the person's topics.
func (b *Bot) briefNews(ctx context.Context, set settings.Settings, p store.Briefing, lang string, since time.Time) []baseprog.Article {
	topics := b.topicsOf(ctx, set, p.ID)
	each := max(2, briefItems/len(topics))
	var out []baseprog.Article
	seen := map[string]bool{}
	for _, t := range topics {
		got, err := b.c.Tools.News.News(ctx, t, lang, briefItems)
		if err != nil {
			b.c.Log.Info("brief", "err", err)
			continue
		}
		taken := 0
		for _, a := range got {
			if len(out) < briefItems && taken < each && !seen[a.URL] && a.At.After(since) {
				seen[a.URL], out = true, append(out, a)
				taken++
			}
		}
	}
	return out
}
