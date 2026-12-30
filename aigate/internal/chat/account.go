package chat

import (
	"context"
	"errors"
	"time"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"

	"github.com/mrjvadi/aigate/internal/price"
	"github.com/mrjvadi/aigate/internal/store"
)

const mtok = 1_000_000

// Status answers a bot about itself.
func (s *Service) Status(ctx context.Context, req aiv1.StatusRequest) (aiv1.StatusReply, error) {
	row, err := s.authenticate(ctx, req.InstanceAuth)
	if err != nil {
		return aiv1.StatusReply{}, err
	}
	payer, err := s.owner(ctx, req.Instance)
	if err != nil {
		return aiv1.StatusReply{}, err
	}
	return s.describe(ctx, req.Instance, payer, row)
}

// OwnerStatus answers the panel about one of the signed-in owner's bots.
func (s *Service) OwnerStatus(ctx context.Context, req aiv1.OwnerStatusRequest) (aiv1.StatusReply, error) {
	if err := s.owned(ctx, req.Owner); err != nil {
		return aiv1.StatusReply{}, err
	}
	row, err := s.Store.Instance(ctx, req.Instance)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return aiv1.StatusReply{}, err
	}
	return s.describe(ctx, req.Instance, req.User, row)
}

// OwnerSet is the owner's switch. A key is returned only when one is issued.
func (s *Service) OwnerSet(ctx context.Context, req aiv1.OwnerSetRequest) (aiv1.OwnerSetReply, error) {
	out := aiv1.OwnerSetReply{Enabled: req.Enabled, DailyLimitNano: req.DailyLimitNano}
	if err := s.owned(ctx, req.Owner); err != nil {
		return out, err
	}
	row, err := s.Store.Instance(ctx, req.Instance)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return out, err
	}
	next := store.Instance{Enabled: req.Enabled, DailyLimit: req.DailyLimitNano}
	if req.NewKey || (req.Enabled && len(row.KeyHash) == 0) {
		if out.InstanceKey, err = newInstanceKey(); err != nil {
			return out, err
		}
		next.KeyHash = hashKey(out.InstanceKey)
	}
	return out, s.Store.SetInstance(ctx, req.Instance, next, req.User)
}

func (s *Service) describe(ctx context.Context, instance, payer string, row store.Instance) (aiv1.StatusReply, error) {
	v, err := s.Store.Settings(ctx)
	if err != nil {
		return aiv1.StatusReply{}, err
	}
	out := aiv1.StatusReply{On: row.Enabled && v.Enabled, Enabled: row.Enabled, ServiceOn: v.Enabled,
		DailyLimitNano: row.DailyLimit, Models: []aiv1.ModelPrice{}, PricesAvailable: s.rateFresh(v)}
	if out.Models, err = s.priceList(ctx, v, out.PricesAvailable); err != nil {
		return out, err
	}
	out.Balance, out.BalanceNano = s.balance(ctx, payer)
	now := s.Now().UTC()
	if out.TodayNano, err = s.Store.PayerDay(ctx, payer, now); err != nil {
		return out, err
	}
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	use, err := s.Store.InstanceUse(ctx, instance, payer, month)
	out.MonthCalls, out.MonthNano = use.Calls, use.Price
	out.MonthUsage = aiv1.Usage{InputTokens: use.Input, OutputTokens: use.Output}
	return out, err
}

func (s *Service) priceList(ctx context.Context, v aiv1.Settings, priced bool) ([]aiv1.ModelPrice, error) {
	models, err := s.Store.Models(ctx)
	if err != nil {
		return nil, err
	}
	terms := price.Terms{MarkupBP: v.MarkupBP, RateNanoUSDPerTON: v.RateNanoUSDPerTON}
	out := []aiv1.ModelPrice{}
	for _, m := range models {
		if !sellable(m) {
			continue
		}
		p := aiv1.ModelPrice{Alias: m.Alias, MaxOutputTokens: m.MaxOutputTokens}
		if priced {
			if p.InputNanoPerMTok, err = perMTok(terms, m.InputNanoUSDPerMTok); err != nil {
				return nil, err
			}
			if p.OutputNanoPerMTok, err = perMTok(terms, m.OutputNanoUSDPerMTok); err != nil {
				return nil, err
			}
		}
		out = append(out, p)
	}
	return out, nil
}

func perMTok(t price.Terms, nanoUSD int64) (int64, error) {
	cost, err := price.Tokens(mtok, 0, nanoUSD, 0)
	if err != nil {
		return 0, err
	}
	return t.Nano(cost)
}

// balance includes what is already held for AI: it is still the owner's to
// spend here.
func (s *Service) balance(ctx context.Context, payer string) (string, int64) {
	n, err := s.Balances.Balance(ctx, payer)
	if err != nil {
		return aiv1.BalanceUnknown, 0
	}
	held, err := s.Store.HasOpenHold(ctx, payer)
	if err != nil {
		return aiv1.BalanceUnknown, n
	}
	if n > 0 || held {
		return aiv1.BalanceOK, n
	}
	return aiv1.BalanceEmpty, n
}
