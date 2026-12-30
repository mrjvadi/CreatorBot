package promoplan

import (
	"context"
	"strconv"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

// Source is the ad buttons that are on at a moment, best first, at most max.
// *Puller implements it; it never fails (no plan, no ads).
type Source interface {
	Active(ctx context.Context, now time.Time, max int) []linkv1.PlanButton
}

// The bot's own cap on ad buttons («حداکثر دکمهٔ تبلیغ»).
const (
	// SettingMax is the settings key of the cap for a bot that keeps it as a
	// plain setting.
	SettingMax = "promo.max_buttons"
	// DefaultMax is the cap when nothing was saved.
	DefaultMax = 5
	// MaxCap is the largest cap an owner may set (0 switches ads off).
	MaxCap = 10
)

// ClampMax reads a saved cap. An empty or unreadable value is the default, so
// a damaged row never turns ads into something else.
func ClampMax(raw string) int {
	n, err := strconv.Atoi(raw)
	if err != nil || !ValidMax(n) {
		return DefaultMax
	}
	return n
}

// ValidMax reports whether n may be saved as the cap.
func ValidMax(n int) bool { return n >= 0 && n <= MaxCap }
