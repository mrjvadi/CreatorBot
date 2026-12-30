package chat

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/aigate/internal/price"
	"github.com/mrjvadi/aigate/internal/store"
	"github.com/mrjvadi/aigate/internal/upstream"
)

// job is one admitted chat on its way.
type job struct {
	req         aiv1.ChatRequest
	payer       string
	fingerprint []byte
	settings    aiv1.Settings
	model       aiv1.Model
	terms       price.Terms
	maxOutput   int
	// maxPrice and maxCost are the most this call can come to.
	maxPrice, maxCost int64
	dailyLimit        int64
}

// Chat answers one request. The returned Delivery holds the reply; the caller
// sends it and then reports with Done whether it left, which is what charges.
func (s *Service) Chat(ctx context.Context, req aiv1.ChatRequest) (*Delivery, error) {
	received := s.Now()
	row, err := s.authenticate(ctx, req.InstanceAuth)
	if err != nil {
		return nil, err
	}
	if !row.Enabled {
		return nil, denied(aiv1.ReasonAIOff)
	}
	fp, err := fingerprint(req)
	if err != nil {
		return nil, err
	}
	if d, err := s.replay(ctx, req, fp); d != nil || err != nil {
		return d, err
	}
	j, err := s.admit(ctx, req, row, fp)
	if err != nil {
		return nil, err
	}
	if err := s.claim(ctx, j); errors.Is(err, store.ErrKeyExists) {
		return s.replay(ctx, req, fp)
	} else if err != nil {
		return nil, refusalFor(err)
	}
	return s.call(ctx, j, received)
}

// replay answers a key that was seen before; (nil, nil) means it is new.
func (s *Service) replay(ctx context.Context, req aiv1.ChatRequest, fp []byte) (*Delivery, error) {
	prev, err := s.Store.Lookup(ctx, req.Instance, req.Key)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	case string(prev.Fingerprint) != string(fp):
		return nil, refuse(errorsv1.CodeConflict, aiv1.ReasonKeyReused)
	case prev.State == store.StatePending:
		return nil, later(aiv1.ReasonInProgress)
	case prev.State == store.StateFailed:
		return nil, denied(aiv1.ReasonUpstreamError)
	case prev.State == store.StateLost:
		return nil, denied(aiv1.ReasonOutcomeUnknown)
	}
	r, ok := s.answers.get(req.Instance, req.Key)
	if !ok {
		return nil, denied(aiv1.ReasonAnswerUnavailable)
	}
	r.Replayed = true
	return &Delivery{Reply: r}, nil
}

// admit checks everything that needs no money to be reserved.
func (s *Service) admit(ctx context.Context, req aiv1.ChatRequest, row store.Instance, fp []byte) (*job, error) {
	j := &job{req: req, fingerprint: fp, dailyLimit: row.DailyLimit}
	var err error
	if j.settings, err = s.Store.Settings(ctx); err != nil {
		return nil, err
	}
	if !j.settings.Enabled {
		return nil, denied(aiv1.ReasonAIOff)
	}
	if !s.rateFresh(j.settings) {
		return nil, denied(aiv1.ReasonRateUnavailable)
	}
	j.terms = price.Terms{MarkupBP: j.settings.MarkupBP, RateNanoUSDPerTON: j.settings.RateNanoUSDPerTON}
	j.model, err = s.Store.Model(ctx, req.Model)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !sellable(j.model)) {
		return nil, denied(aiv1.ReasonUnknownModel)
	}
	if err != nil {
		return nil, err
	}
	if j.payer, err = s.owner(ctx, req.Instance); err != nil {
		return nil, err
	}
	return j, j.bound()
}

func (s *Service) rateFresh(v aiv1.Settings) bool {
	age := s.Now().Unix() - v.RateSetUnix
	return v.RateNanoUSDPerTON > 0 && age <= v.RateTTLSeconds
}

func sellable(m aiv1.Model) bool { return m.Enabled && m.Validate() == nil }

// bound works out the most the call can cost. A token is at least one byte, so
// the request's size in bytes bounds its input tokens.
func (j *job) bound() error {
	j.maxOutput = j.model.MaxOutputTokens
	if n := j.req.MaxOutputTokens; n > 0 && n < j.maxOutput {
		j.maxOutput = max(n, minOutput)
	}
	size, err := inputSize(j.req)
	if err != nil {
		return err
	}
	j.maxCost, err = price.Tokens(size, int64(j.maxOutput), j.model.InputNanoUSDPerMTok, j.model.OutputNanoUSDPerMTok)
	if err == nil {
		j.maxPrice, err = j.terms.Nano(j.maxCost)
	}
	if err != nil {
		return fmt.Errorf("bound the price: %w", err)
	}
	return nil
}

const (
	// minOutput is the smallest answer every provider accepts.
	minOutput       = 16
	perMessageBytes = 16
)

func inputSize(req aiv1.ChatRequest) (int64, error) {
	raw, err := json.Marshal(struct {
		M []aiv1.Message
		T []aiv1.Tool
	}{req.Messages, req.Tools})
	if err != nil {
		return 0, fmt.Errorf("size the request: %w", err)
	}
	if len(raw) > aiv1.MaxRequestBytes {
		return 0, denied(aiv1.ReasonTooLarge)
	}
	return int64(len(raw) + perMessageBytes*len(req.Messages)), nil
}

// fingerprint tells two different requests under one key apart without keeping
// their text.
func fingerprint(req aiv1.ChatRequest) ([]byte, error) {
	req.InstanceKey = ""
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("fingerprint: %w", err)
	}
	h := sha256.Sum256(raw)
	return h[:], nil
}

func (j *job) call() upstream.Call {
	targets := []upstream.Target{{Upstream: j.model.Upstream, Model: j.model.Model}}
	if j.model.FallbackUpstream != "" {
		targets = append(targets, upstream.Target{Upstream: j.model.FallbackUpstream, Model: j.model.FallbackModel})
	}
	return upstream.Call{Targets: targets, Messages: j.req.Messages, Tools: j.req.Tools, MaxOutput: j.maxOutput,
		MaxInNanoUSDPerMTok: j.model.InputNanoUSDPerMTok, MaxOutNanoUSDPerMTok: j.model.OutputNanoUSDPerMTok}
}
