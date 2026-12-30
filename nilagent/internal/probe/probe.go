// Package probe checks that the model, the search and the browser answer.
package probe

import (
	"context"
	"errors"
	"sync"
	"time"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"

	"github.com/mrjvadi/nilagent/internal/llm"
	"github.com/mrjvadi/nilagent/internal/prices"
	"github.com/mrjvadi/nilagent/internal/search"
)

// Every is how often the checks run by themselves.
const Every = 10 * time.Minute

// Check is one dependency's last answer. Error is a short class, never a
// message of the dependency.
type Check struct {
	ID        string     `json:"id,omitempty"`
	OK        bool       `json:"ok"`
	Ms        int64      `json:"ms"`
	Error     string     `json:"error"`
	CheckedAt *time.Time `json:"checked_at"`
}

// Report is the checks.
type Report struct {
	Model, Search, Browser, Prices Check
}

// Model is the part of the model client a check needs.
type Model interface {
	Complete(ctx context.Context, r llm.Request) (llm.Answer, error)
}

// Searcher is the part of the search client a check needs.
type Searcher interface {
	Search(ctx context.Context, query string, news bool, n int) ([]search.Result, error)
}

// Pinger is the browser.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Probe runs the checks and keeps the last answers. A nil Search or Browser is
// one that is not configured.
type Probe struct {
	Model   Model
	Search  Searcher
	Browser Pinger
	Prices  prices.Source
	// ModelID is the model in use now.
	ModelID func(context.Context) string
	Now     func() time.Time

	mu   sync.Mutex
	last Report
}

var errNone = errors.New("not configured")

// Last is the latest report.
func (p *Probe) Last(ctx context.Context) Report {
	id := p.ModelID(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.last
	r.Model.ID = id
	return r
}

// Run checks them all now.
func (p *Probe) Run(ctx context.Context) Report {
	id := p.ModelID(ctx)
	var r Report
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		r.Prices = p.time(ctx, func(ctx context.Context) error {
			if p.Prices == nil {
				return errNone
			}
			_, err := p.Prices.Toman(ctx, "USD")
			return err
		})
	}()
	go func() {
		defer wg.Done()
		r.Model = p.time(ctx, func(ctx context.Context) error {
			_, err := p.Model.Complete(ctx, llm.Request{Model: id, Messages: []aiv1.Message{{Role: "user", Content: "Reply with OK."}}})
			return err
		})
	}()
	go func() {
		defer wg.Done()
		r.Search = p.time(ctx, func(ctx context.Context) error {
			if p.Search == nil {
				return errNone
			}
			got, err := p.Search.Search(ctx, "news", false, 1)
			if err == nil && len(got) == 0 {
				return errors.New("no results")
			}
			return err
		})
	}()
	go func() {
		defer wg.Done()
		r.Browser = p.time(ctx, func(ctx context.Context) error {
			if p.Browser == nil {
				return errNone
			}
			return p.Browser.Ping(ctx)
		})
	}()
	wg.Wait()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last = r
	r.Model.ID = id
	return r
}

func (p *Probe) time(ctx context.Context, f func(context.Context) error) Check {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	start := p.Now()
	err := f(ctx)
	end := p.Now()
	c := Check{OK: err == nil, Ms: end.Sub(start).Milliseconds(), CheckedAt: &end}
	if err != nil {
		c.Error = reason(err)
	}
	return c
}

func reason(err error) string {
	var model *llm.Error
	switch {
	case errors.As(err, &model):
		return model.Class
	case errors.Is(err, errNone):
		return "not_configured"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	}
	return "unreachable"
}
