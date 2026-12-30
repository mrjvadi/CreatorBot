package bot

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/agent"
)

const (
	// hold is how long an answer may take before the first line is sent, gap
	// the least time between two edits of it.
	hold = 700 * time.Millisecond
	gap  = 2 * time.Second
)

// progress is the one message of an answer being made: a short line in reply to
// the question, edited as the steps go, and at the end turned into the answer.
type progress struct {
	b *Bot
	v visit

	mu   sync.Mutex
	text string
	msg  int64
	wake chan struct{}
	quit chan struct{}
	done chan struct{}
}

// progress starts the line that says what is being done, and nothing else.
func (b *Bot) progress(ctx context.Context, v visit) *progress {
	p := &progress{b: b, v: v, text: v.words.T("working.plain"), wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{})}
	go p.run(ctx)
	return p
}

// wait sleeps for d; false when the run is over meanwhile.
func (p *progress) wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-p.quit:
	case <-ctx.Done():
	}
	return false
}

func (p *progress) current() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.text
}

func (p *progress) run(ctx context.Context) {
	defer close(p.done)
	if !p.wait(ctx, p.b.c.Hold) {
		return
	}
	// A message on its way out is not cut off, or its id would be lost.
	sending, cancel := context.WithTimeout(context.WithoutCancel(ctx), quickTimeout)
	defer cancel()
	shown := p.current()
	m, err := p.b.sendReply(sending, p.v, escape(shown), nil)
	if err != nil {
		p.b.c.Log.Debug("first line", "err", err)
		return
	}
	p.msg = m.MessageID
	for p.wait(ctx, p.b.c.Gap) {
		text := p.current()
		if text == shown {
			select {
			case <-p.wake:
				continue
			case <-p.quit:
			case <-ctx.Done():
			}
			return
		}
		err := p.b.c.TG.EditMessageOpts(ctx, p.v.chat, p.msg, p.b.safe(escape(text)),
			tg.SendOpts{ParseMode: "HTML", NoLinkPreview: true})
		if after, ok := retryAfter(err); ok {
			if !p.wait(ctx, after) {
				return
			}
			continue
		}
		if err != nil {
			p.b.c.Log.Debug("status message", "err", err)
		}
		shown = text
	}
}

// step shows the tool about to run.
func (p *progress) step(_ context.Context, s agent.Step) {
	key := "status." + s.Tool
	switch s.Tool {
	case "web_search", "open_page", "screenshot", "calculate", "read_file", "market_price", "news_latest", "check_claim":
	default:
		key = "status.other"
	}
	what := s.Detail
	if s.Tool == "market_price" {
		code := screenLang(p.v.set, p.v.person)
		what = itemNames(p.b.c.Words.Printer(code), code, strings.Fields(strings.NewReplacer("[", " ", "]", " ", ",", " ", "\"", " ").Replace(s.Detail)))
		if what == "" {
			key = "status.price"
		}
	}
	text := p.v.words.T(key, lang.V{"what": what})
	if p.b.c.Leaks.Leaks(text) {
		text = p.v.words.T("status.other")
	}
	p.mu.Lock()
	p.text = text
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// end stops the edits and gives the message the answer takes the place of, 0
// when none was sent.
func (p *progress) end() int64 {
	close(p.quit)
	<-p.done
	return p.msg
}
