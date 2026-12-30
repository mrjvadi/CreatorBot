package runreport

import (
	"html"
	"strings"

	"github.com/mrjvadi/products/kit/lang"
)

func stateKey(state string) string {
	switch state {
	case StateWaiting:
		return "runreport.state.waiting"
	case StateEnded:
		return "runreport.state.ended"
	}
	return "runreport.state.running"
}

func reasonKey(reason string) string {
	switch reason {
	case EndMembers:
		return "runreport.reason.members"
	case EndViewers:
		return "runreport.reason.viewers"
	case EndTime:
		return "runreport.reason.time"
	case EndManual:
		return "runreport.reason.manual"
	case EndRemoved:
		return "runreport.reason.removed"
	case EndSends:
		return "runreport.reason.sends"
	}
	return "runreport.reason.restarted"
}

// Text is the report as a bot message (Telegram HTML) in the language of p. It
// names nobody, so it is also what a shared link shows.
func (r Report) Text(p lang.Printer) string {
	var b strings.Builder
	line := func(key string, v lang.V) { b.WriteString(p.T(key, v) + "\n") }
	line("runreport.title", lang.V{"id": r.ID})
	b.WriteString(html.EscapeString(r.Label) + "\n\n")
	if r.EndReason != "" {
		line("runreport.state_reason", lang.V{"state": p.T(stateKey(r.State)), "reason": p.T(reasonKey(r.EndReason))})
	} else {
		line("runreport.state", lang.V{"state": p.T(stateKey(r.State))})
	}
	if r.Outage != nil {
		line("runreport.outage", lang.V{"time": p.DateTime(r.Outage.ValidUntil)})
	}
	if r.Lost != nil {
		line("runreport.lost", lang.V{"count": r.Lost.Events, "time": p.DateTime(r.Lost.At)})
	}
	if r.Times != nil {
		line("runreport.started", lang.V{"time": p.DateTime(r.Times.StartedAt)})
		if r.Times.EndedAt != nil {
			line("runreport.ended", lang.V{"time": p.DateTime(*r.Times.EndedAt)})
		}
	}
	countLines(line, r)
	postLines(line, &b, p, r)
	remainingLines(line, r.Remaining)
	return strings.TrimSpace(b.String())
}

// countLines are the figures, and the ones that cannot be measured.
func countLines(line func(string, lang.V), r Report) {
	for _, f := range []struct {
		key string
		n   *int
	}{{"runreport.viewers", r.Viewers}, {"runreport.joined", r.Joined}, {"runreport.still_in", r.StillIn}, {"runreport.left", r.Left}} {
		if f.n != nil {
			line(f.key, lang.V{"n": *f.n})
		}
	}
	for _, key := range r.Unavailable {
		if name := unavailableKey(key); name != "" {
			line(name, nil)
		}
	}
}

func remainingLines(line func(string, lang.V), rem *Remaining) {
	if rem == nil {
		return
	}
	if rem.Members != nil {
		line("runreport.rem_members", lang.V{"n": *rem.Members})
	}
	if rem.Viewers != nil {
		line("runreport.rem_viewers", lang.V{"n": *rem.Viewers})
	}
}

func unavailableKey(key string) string {
	switch key {
	case ShowViewers:
		return "runreport.viewers.unavailable"
	case ShowMembers:
		return "runreport.joined.unavailable"
	case ShowLeft:
		return "runreport.left.unavailable"
	}
	return ""
}

func postKey(status string) string {
	switch status {
	case PostLive:
		return "runreport.post.live"
	case PostFinished:
		return "runreport.post.finished"
	case PostManual:
		return "runreport.post.manual"
	case PostBotLeft:
		return "runreport.post.bot_left"
	}
	return "runreport.post.failed"
}

// textPosts is how many sends a message lists; the panel lists the rest.
const textPosts = 5

func postLines(line func(string, lang.V), b *strings.Builder, p lang.Printer, r Report) {
	if r.Sends > 0 {
		line("runreport.sends", lang.V{"n": r.Sends})
	}
	for _, post := range r.Posts[:min(len(r.Posts), textPosts)] {
		parts := []string{"• " + html.EscapeString(post.Chat), p.T(postKey(post.Status))}
		if post.SentAt != nil {
			parts = append(parts, p.DateTime(*post.SentAt))
		}
		if post.Link != "" {
			parts = append(parts, html.EscapeString(post.Link))
		}
		b.WriteString(strings.Join(parts, " | ") + "\n")
	}
}
