package bank

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mrjvadi/nilagent/internal/llm"
)

// Upkeep is what the background refreshing reads and counts in.
type Upkeep interface {
	ExpiringEntries(ctx context.Context, before time.Time, limit int) ([]Entry, error)
	TakeCalls(ctx context.Context, day string, n, max int) (bool, error)
	Count(ctx context.Context, day string, answered, learned, refreshed int) error
	PopularTopics(ctx context.Context, limit int) ([]string, error)
}

// Keeper brings the bank up to date at night, one thing at a time, so that
// people's questions come first.
type Keeper struct {
	Bank  *Bank
	Store Upkeep
	Zone  *time.Location

	rest  time.Time            // no calls until then, after the model refused
	tried map[string]time.Time // topics looked at
}

const (
	nightFrom, nightTo = 1, 7
	// callsEach is what one refresh may cost.
	callsEach = 2
	ahead     = 6 * time.Hour
	restFor   = 6 * time.Hour
)

// Tick does at most one refresh. limit is the day's model calls allowed.
func (k *Keeper) Tick(ctx context.Context, limit int) error {
	now := k.Bank.Now()
	local := now.In(k.Zone)
	if h := local.Hour(); h < nightFrom || h >= nightTo || now.Before(k.rest) || limit < callsEach {
		return nil
	}
	day := local.Format("2006-01-02")
	due, err := k.Store.ExpiringEntries(ctx, now.Add(ahead), 1)
	if err != nil {
		return fmt.Errorf("bank: %w", err)
	}
	var topic string
	if len(due) == 0 {
		if topic, err = k.topic(ctx, now); err != nil || topic == "" {
			return err
		}
	}
	if ok, err := k.Store.TakeCalls(ctx, day, callsEach, limit); err != nil || !ok {
		return err
	}
	if topic != "" {
		n, err := k.follow(ctx, topic)
		k.quota(err)
		if err != nil {
			return err
		}
		return k.Store.Count(ctx, day, 0, n, 0)
	}
	return k.refresh(ctx, day, due[0])
}

func (k *Keeper) refresh(ctx context.Context, day string, e Entry) error {
	_, err := k.Bank.Refresh(ctx, e)
	k.quota(err)
	if err != nil {
		// Put off, so that one entry that cannot be read does not hold the rest.
		e.ExpiresAt = k.Bank.Now().Add(restFor + ahead)
		_, serr := k.Bank.Store.SaveEntry(ctx, e)
		return errors.Join(err, serr)
	}
	return k.Store.Count(ctx, day, 0, 0, 1)
}

func (k *Keeper) quota(err error) {
	var model *llm.Error
	if errors.As(err, &model) && model.Class == "busy" {
		k.rest = k.Bank.Now().Add(restFor)
	}
}

// topic is a much followed one not looked at today.
func (k *Keeper) topic(ctx context.Context, now time.Time) (string, error) {
	list, err := k.Store.PopularTopics(ctx, 5)
	if err != nil {
		return "", fmt.Errorf("bank: %w", err)
	}
	if k.tried == nil {
		k.tried = map[string]time.Time{}
	}
	for _, t := range list {
		if now.Sub(k.tried[t]) > 24*time.Hour {
			k.tried[t] = now
			return t, nil
		}
	}
	return "", nil
}

func (k *Keeper) follow(ctx context.Context, topic string) (int, error) {
	pages, err := k.Bank.pages(ctx, topic)
	if errors.Is(err, ErrNoSources) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	lang := "en"
	for _, r := range topic {
		if r >= 0x600 && r <= 0x6ff {
			lang = "fa"
		}
	}
	return k.Bank.Learn(ctx, topic, lang, pages)
}
