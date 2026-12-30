package chat

import (
	"context"
	"errors"
	"time"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"

	"github.com/mrjvadi/aigate/internal/price"
	"github.com/mrjvadi/aigate/internal/store"
	"github.com/mrjvadi/aigate/internal/upstream"
)

const (
	// upstreamBudget bounds the whole call, its one retry included.
	upstreamBudget = 70 * time.Second
	// deliveryWindow is how long after receiving a request the caller is still
	// certainly waiting for it.
	deliveryWindow = aiv1.ChatTimeout - 5*time.Second
	settleTimeout  = 10 * time.Second
)

// Delivery is a reply waiting to be sent. Nothing is charged until Done says it
// was.
type Delivery struct {
	Reply aiv1.ChatReply

	// deadline is zero for a replay, which charges nothing.
	deadline time.Time
	charge   *store.Settlement
	svc      *Service
}

// Expired reports that the caller has stopped waiting.
func (d *Delivery) Expired() bool {
	return !d.deadline.IsZero() && d.svc.Now().After(d.deadline)
}

// Done records the outcome: charged when the reply left in time, otherwise a
// loss of the platform's. It does nothing for a replay.
func (d *Delivery) Done(ctx context.Context, sent bool) error {
	if d.charge == nil {
		return nil
	}
	v := *d.charge
	if !sent {
		v.Kind, v.Price = store.KindLost, 0
	}
	v.Now = d.svc.Now()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer cancel()
	_, err := d.svc.Store.Settle(ctx, v)
	if errors.Is(err, store.ErrNotPending) {
		return nil
	}
	return err
}

// call sends a claimed job upstream and prices what came back.
func (s *Service) call(ctx context.Context, j *job, received time.Time) (*Delivery, error) {
	upCtx, cancel := context.WithTimeout(ctx, upstreamBudget)
	defer cancel()
	a, err := s.Upstream.Complete(upCtx, j.call())
	v := store.Settlement{Instance: j.req.Instance, Key: j.req.Key, Upstream: a.Target.Upstream,
		UpstreamModel: a.Target.Model, InputTokens: a.InputTokens, OutputTokens: a.OutputTokens}
	if err != nil {
		var e *upstream.Error
		if errors.As(err, &e) && e.Class == upstream.Unknown {
			v.Kind, v.CostUnknown = store.KindLost, true
		}
		s.Log.Warn("upstream call failed", "instance", j.req.Instance, "model", j.model.Alias, "err", err)
		return nil, s.abandon(ctx, v)
	}
	cost, known, err := costOf(j, a)
	if err != nil || !known {
		// An answer nobody can price is neither given away nor guessed at.
		s.Log.Error("answer cannot be priced, withheld", "instance", j.req.Instance, "upstream", a.Target.Upstream)
		v.Kind, v.CostUnknown = store.KindLost, true
		return nil, s.abandon(ctx, v)
	}
	v.Cost = cost
	if a.Empty() {
		v.Kind = store.KindLost
		return nil, s.abandon(ctx, v)
	}
	return s.deliver(j, a, v, received), nil
}

// costOf is the upstream cost: the provider's real figure when it gives one,
// the price table applied to its token counts otherwise.
func costOf(j *job, a upstream.Answer) (nano int64, known bool, err error) {
	if a.CostUSD != "" {
		nano, err = price.NanoUSD(a.CostUSD)
		return nano, err == nil, err
	}
	if !a.Usable() {
		return 0, false, nil
	}
	nano, err = price.Tokens(a.InputTokens, a.OutputTokens, j.model.InputNanoUSDPerMTok, j.model.OutputNanoUSDPerMTok)
	return nano, err == nil, err
}

// abandon settles a call that gave the caller nothing.
func (s *Service) abandon(ctx context.Context, v store.Settlement) error {
	v.Now = s.Now()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer cancel()
	if _, err := s.Store.Settle(ctx, v); err != nil && !errors.Is(err, store.ErrNotPending) {
		// The key stays pending; the sweeper settles it as lost.
		s.Log.Error("settle failed call", "instance", v.Instance, "err", err)
	}
	return denied(aiv1.ReasonUpstreamError)
}

func (s *Service) deliver(j *job, a upstream.Answer, v store.Settlement, received time.Time) *Delivery {
	nano, err := j.terms.Nano(v.Cost)
	if err != nil {
		nano = j.maxPrice
	}
	// The hold covers no more than was reserved; an excess is the platform's.
	v.Kind, v.Price = store.KindCharge, min(nano, j.maxPrice)
	reply := aiv1.ChatReply{Text: a.Text, ToolCalls: a.ToolCalls, FinishReason: a.FinishReason, PriceNano: v.Price,
		Usage: aiv1.Usage{InputTokens: a.InputTokens, OutputTokens: a.OutputTokens}}
	s.answers.put(j.req.Instance, j.req.Key, reply)
	return &Delivery{Reply: reply, deadline: received.Add(deliveryWindow), charge: &v, svc: s}
}
