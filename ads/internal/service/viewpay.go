package service

import (
	"context"

	"github.com/mrjvadi/ads/internal/settle"
	"github.com/mrjvadi/ads/internal/store"
)

// addViewDues hands every (campaign, bot) with unpaid views to add.
//
// What is owed is the whole count's worth minus what was already paid for it
// (settle.ViewsEarned floors once, over the count), so a view is paid once
// however many passes run, and the sum paid is never more than the count is
// worth. The campaign's ceiling is applied by add.
func (s *Service) addViewDues(ctx context.Context, add func(inst, owner string, free bool, c store.Campaign, owed int64, member *store.Paid)) error {
	dues, err := s.store.ViewDues(ctx)
	if err != nil {
		return err
	}
	for _, d := range dues {
		if d.Campaign.State == store.CampaignPaused {
			continue
		}
		owed := settle.Owed(settle.ViewsEarned(d.Views, d.Campaign.Price100, d.RateBps), d.Paid)
		if owed > 0 {
			add(d.Instance, d.Owner, d.Free, d.Campaign, owed, nil)
		}
	}
	return nil
}

// accruedViews is what views have earned and not yet settled, gross, for one
// bot or all: the console's "since the last payout" figure, view part.
func (s *Service) accruedViews(ctx context.Context, instance string, freeShareBps int) (int64, error) {
	dues, err := s.store.ViewDues(ctx)
	if err != nil {
		return 0, s.storeErr("view dues", err)
	}
	var sum int64
	for _, d := range dues {
		if instance != "" && d.Instance != instance {
			continue
		}
		owed := settle.Owed(settle.ViewsEarned(d.Views, d.Campaign.Price100, d.RateBps), d.Paid)
		if d.Free {
			owed = settle.Portion(owed, freeShareBps)
		}
		sum += owed
	}
	return sum, nil
}
