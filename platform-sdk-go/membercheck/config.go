package membercheck

import "time"

// Config is the tuning. Zero values take the defaults, except the per-caller
// limit: a zero CallerRate means no per-caller limit at all.
type Config struct {
	MemberTTL    time.Duration // default 10m
	NonMemberTTL time.Duration // default 1m
	CacheMax     int           // default 100000

	TGRate  float64 // Telegram calls per second, default 20
	TGBurst int     // default 40

	// CallerRate is the per-caller checks per second; 0 turns the limit off.
	CallerRate  float64
	CallerBurst int // default 4 x CallerRate, at least 1
	// CallerRates overrides CallerRate by caller name. The burst scales with
	// the rate, so a caller allowed ten times the rate gets ten times the burst.
	CallerRates map[string]float64

	// TelegramTimeout bounds one getChatMember. A slower answer is worth less
	// than an honest "later". Default 2.5s.
	TelegramTimeout time.Duration

	// LostTTL is how long "the bot is not in that chat" learned from a
	// Telegram error is believed. A my_chat_member update is believed until
	// the next one; an error is only a snapshot. Default 1m.
	LostTTL time.Duration
}

func (c *Config) defaults() {
	if c.MemberTTL <= 0 {
		c.MemberTTL = 10 * time.Minute
	}
	if c.NonMemberTTL <= 0 {
		c.NonMemberTTL = time.Minute
	}
	if c.CacheMax <= 0 {
		c.CacheMax = 100_000
	}
	if c.TGRate <= 0 {
		c.TGRate = 20
	}
	if c.TGBurst <= 0 {
		c.TGBurst = 40
	}
	if c.CallerRate > 0 && c.CallerBurst <= 0 {
		c.CallerBurst = max(1, int(c.CallerRate*4))
	}
	if c.TelegramTimeout <= 0 {
		c.TelegramTimeout = 2500 * time.Millisecond
	}
	if c.LostTTL <= 0 {
		c.LostTTL = time.Minute
	}
}
