// Package search answers the products' custom emoji searches by asking tgagent,
// with a day's cache and a limit per bot. A product sees set names and emoji
// ids, never the account that searched.
package search

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	emojiv1 "github.com/mrjvadi/platform-contracts/emoji/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"
)

// Agent runs one tgagent tool on the account the daemon chooses.
type Agent interface {
	Call(ctx context.Context, tool string, args any) (json.RawMessage, error)
}

// Limits of what reaches Telegram; answers from the cache cost nothing.
type Limits struct {
	// PerBot is how many searches one bot may cause in Window.
	PerBot int
	// Total protects the account whatever the bots claim to be.
	Total  int
	Window time.Duration
}

// DefaultLimits suit one searching account.
func DefaultLimits() Limits { return Limits{PerBot: 30, Total: 120, Window: 10 * time.Minute} }

// Service answers emojiv1.SubjSearch.
type Service struct {
	agent Agent
	log   *slog.Logger
	cache *cache
	meter *meter
	off   *switchedOff
}

// New builds the service; now is time.Now outside tests.
func New(agent Agent, limits Limits, now func() time.Time, log *slog.Logger) *Service {
	return &Service{agent: agent, log: log, cache: newCache(now), meter: newMeter(limits, now), off: &switchedOff{now: now}}
}

// Handle answers one request body. Refusals are values, never errors.
func (s *Service) Handle(ctx context.Context, body []byte) (any, error) {
	req, ok := read(body)
	if !ok {
		return refuse(errorsv1.CodeInvalidArgument, ""), nil
	}
	query := ""
	if req.Kind != emojiv1.KindFeatured {
		query = strings.ToLower(strings.TrimSpace(req.Query))
	}
	key := req.Kind + "\x00" + query
	if reply, ok := s.cache.get(key); ok {
		return errorsv1.Ok(reply), nil
	}
	// Off is not "too many": a panel asking before the grant keeps saying off.
	if s.off.is() {
		return refuse(errorsv1.CodeFailedPrecondition, emojiv1.ReasonOff), nil
	}
	if !s.meter.take(req.Instance) {
		return refuse(errorsv1.CodeResourceExhausted, emojiv1.ReasonLimited), nil
	}
	reply, fail := s.ask(ctx, req.Kind, query)
	if fail != nil {
		if errorsv1.Reason(fail) == emojiv1.ReasonOff {
			s.off.remember()
			s.meter.giveBack(req.Instance)
		}
		return errorsv1.Fail[emojiv1.SearchReply](fail), nil
	}
	s.cache.put(key, reply)
	return errorsv1.Ok(reply), nil
}

func read(body []byte) (emojiv1.SearchRequest, bool) {
	var req emojiv1.SearchRequest
	return req, json.Unmarshal(body, &req) == nil && req.Validate() == nil
}

func refuse(code errorsv1.Code, reason string) errorsv1.Reply[emojiv1.SearchReply] {
	e := errorsv1.New(code, "search refused")
	if reason != "" {
		e = e.WithReason(reason)
	}
	return errorsv1.Fail[emojiv1.SearchReply](e)
}

func (s *Service) ask(ctx context.Context, kind, query string) (emojiv1.SearchReply, *errorsv1.Error) {
	var zero emojiv1.SearchReply
	tool, args := "featured_emoji_sets", map[string]string{}
	switch kind {
	case emojiv1.KindSets:
		tool, args = "search_emoji_sets", map[string]string{"query": query}
	case emojiv1.KindEmoji:
		tool, args = "search_custom_emoji", map[string]string{"emoticon": query}
	}
	raw, err := s.agent.Call(ctx, tool, args)
	if err != nil {
		return zero, s.translate(tool, err)
	}
	var reply emojiv1.SearchReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		s.log.Error("unreadable answer from tgagent", "tool", tool)
		return zero, errorsv1.New(errorsv1.CodeInternal, "search failed")
	}
	return clean(reply), nil
}

// translate turns tgagent's refusal into what a product may know: search is
// off, wait, or it failed.
func (s *Service) translate(tool string, err error) *errorsv1.Error {
	switch errorsv1.Reason(err) {
	case tgagentv1.ReasonCallerNotAllowed, tgagentv1.ReasonAccountNotFound, tgagentv1.ReasonNotLoggedIn:
		return errorsv1.New(errorsv1.CodeFailedPrecondition, "search is off").WithReason(emojiv1.ReasonOff)
	}
	if errorsv1.CodeOf(err) == errorsv1.CodeResourceExhausted {
		return errorsv1.New(errorsv1.CodeResourceExhausted, "wait").WithReason(emojiv1.ReasonLimited)
	}
	s.log.Warn("search failed", "tool", tool, "code", errorsv1.CodeOf(err), "reason", errorsv1.Reason(err))
	return errorsv1.New(errorsv1.CodeUnavailable, "search failed")
}
