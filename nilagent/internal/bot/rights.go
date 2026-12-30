package bot

import "time"

// telegramMax is the largest file a bot may send, telegramIn the largest it may
// receive, photoMax the largest picture sent as a photo.
const (
	telegramMax = 50 << 20
	telegramIn  = 20 << 20
	photoMax    = 10 << 20
	// reuseFor is how long the same address is not downloaded again.
	reuseFor = 24 * time.Hour
)

// rights are what one person may do with files here.
type rights struct {
	fetch, link bool
	maxMB       int
	// daily is the files a day, days how long a link lives; 0 is no bound.
	daily, days int
}

func (b *Bot) rights(v visit) rights {
	d, f := v.set.Downloads, v.set.Features
	r := rights{fetch: true, link: true, maxMB: d.MaxMB, daily: d.DailyLimit, days: d.LinkDays}
	switch {
	case v.admin:
		r.daily, r.days = 0, 0
	case !v.person.Allowed:
		r.fetch, r.link, r.maxMB = d.GuestDownloads, d.GuestLinks, d.GuestMaxMB
	}
	r.fetch = r.fetch && f.FetchFile && b.c.Files != nil
	r.link = r.link && f.FileLink && b.c.Links != nil && b.c.Files != nil && v.private
	return r
}

// largest is the most bytes a download for Telegram may have: more only when it
// can become a link.
func (r rights) largest() int64 {
	n := int64(r.maxMB) << 20
	if !r.link {
		n = min(n, telegramMax)
	}
	return n
}
