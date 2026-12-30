package aiv1

import (
	"fmt"
	"strings"
)

// Owner is the signed-in person the panel acts for. The panel takes User from
// its own session, never from the browser.
type Owner struct {
	Instance string `json:"instance"`
	// User is "user:<telegram id>".
	User string `json:"user"`
}

// Validate checks both are present.
func (o Owner) Validate() error {
	if o.Instance == "" || !strings.HasPrefix(o.User, "user:") || len(o.User) == len("user:") {
		return fmt.Errorf("aiv1: instance and user are required")
	}
	return nil
}

// OwnerStatusRequest asks for one owned instance.
type OwnerStatusRequest struct{ Owner }

// OwnerSetRequest switches AI on or off.
type OwnerSetRequest struct {
	Owner
	Enabled bool `json:"enabled"`
	// DailyLimitNano is the owner's own cap per UTC day; 0 means none.
	DailyLimitNano int64 `json:"daily_limit_nano"`
	// NewKey asks for a fresh instance key; the old one stops working.
	NewKey bool `json:"new_key,omitempty"`
}

// Validate checks the request.
func (r OwnerSetRequest) Validate() error {
	if r.DailyLimitNano < 0 {
		return fmt.Errorf("aiv1: negative daily limit")
	}
	return r.Owner.Validate()
}

// OwnerSetReply is the switch after the change.
type OwnerSetReply struct {
	Enabled        bool  `json:"enabled"`
	DailyLimitNano int64 `json:"daily_limit_nano"`
	// InstanceKey is set only when a key was just issued. It is shown once:
	// the panel hands it to the bot and keeps no copy.
	InstanceKey string `json:"instance_key,omitempty"`
}

// Admin is embedded in every operator request.
type Admin struct {
	// Actor is the operator's Telegram id, from the panel's session.
	Actor int64 `json:"actor"`
}

// Validate checks the actor.
func (a Admin) Validate() error {
	if a.Actor <= 0 {
		return fmt.Errorf("aiv1: actor is required")
	}
	return nil
}

// Model is one alias: where it goes and what the upstream charges for it.
type Model struct {
	Alias string `json:"alias"`
	// Upstream names an upstream from aigate's configuration file.
	Upstream string `json:"upstream"`
	Model    string `json:"model"`
	// FallbackUpstream and FallbackModel are tried when the first one failed
	// before generating anything. Optional, both or neither.
	FallbackUpstream string `json:"fallback_upstream,omitempty"`
	FallbackModel    string `json:"fallback_model,omitempty"`
	// Upstream prices in nano-USD per million tokens. Required: they size the
	// hold, and price the call when the upstream reports no cost.
	InputNanoUSDPerMTok  int64 `json:"input_nano_usd_per_mtok"`
	OutputNanoUSDPerMTok int64 `json:"output_nano_usd_per_mtok"`
	MaxOutputTokens      int   `json:"max_output_tokens"`
	Enabled              bool  `json:"enabled"`
}

// Bounds on a model.
const (
	MaxOutputCap      = 32_000
	MaxNanoUSDPerMTok = 10_000_000_000_000 // 10 000 USD
)

// Validate checks a model can be priced.
func (m Model) Validate() error {
	switch {
	case m.Alias == "" || len(m.Alias) > 64 || m.Upstream == "" || m.Model == "":
		return fmt.Errorf("aiv1: alias, upstream and model are required")
	case (m.FallbackUpstream == "") != (m.FallbackModel == ""):
		return fmt.Errorf("aiv1: fallback upstream and model go together")
	case m.InputNanoUSDPerMTok <= 0 || m.OutputNanoUSDPerMTok <= 0:
		return fmt.Errorf("aiv1: a model needs an input and an output price")
	case m.InputNanoUSDPerMTok > MaxNanoUSDPerMTok || m.OutputNanoUSDPerMTok > MaxNanoUSDPerMTok:
		return fmt.Errorf("aiv1: price is out of range")
	case m.MaxOutputTokens < 16 || m.MaxOutputTokens > MaxOutputCap:
		return fmt.Errorf("aiv1: max_output_tokens must be 16..%d", MaxOutputCap)
	}
	return nil
}

// ModelsRequest lists the aliases.
type ModelsRequest struct{ Admin }

// ModelsReply is the list.
type ModelsReply struct {
	Models []Model `json:"models"`
}

// ModelSaveRequest creates or replaces an alias.
type ModelSaveRequest struct {
	Admin
	Model Model `json:"model"`
}

// Validate checks the request.
func (r ModelSaveRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	return r.Model.Validate()
}

// Settings are the operator's switches and money rules.
type Settings struct {
	Enabled bool `json:"enabled"`
	// MarkupBP multiplies the upstream cost, in basis points: 10000 is at cost.
	MarkupBP int64 `json:"markup_bp"`
	// RateNanoUSDPerTON is the price of one TON in nano-USD.
	RateNanoUSDPerTON int64 `json:"rate_nano_usd_per_ton"`
	// RateTTLSeconds is how long a rate is usable after it was set.
	RateTTLSeconds int64 `json:"rate_ttl_seconds"`
	// RateSetUnix is when the rate was set (read only).
	RateSetUnix int64 `json:"rate_set_unix,omitempty"`
	// PlatformDayCeilingNanoUSD bounds the upstream spend of one UTC day; 0
	// refuses every call.
	PlatformDayCeilingNanoUSD int64 `json:"platform_day_ceiling_nano_usd"`
	// RequestsPerMinute is per instance.
	RequestsPerMinute int64 `json:"requests_per_minute"`
}

// Bounds on settings.
const (
	MinMarkupBP       = 10_000
	MaxMarkupBP       = 1_000_000
	MaxRateTTLSeconds = 7 * 24 * 3600
)

// Validate checks the settings.
func (s Settings) Validate() error {
	switch {
	case s.MarkupBP < MinMarkupBP || s.MarkupBP > MaxMarkupBP:
		return fmt.Errorf("aiv1: markup_bp must be %d..%d", MinMarkupBP, MaxMarkupBP)
	case s.RateNanoUSDPerTON < 0 || s.PlatformDayCeilingNanoUSD < 0:
		return fmt.Errorf("aiv1: rate and ceiling must not be negative")
	case s.RateTTLSeconds < 60 || s.RateTTLSeconds > MaxRateTTLSeconds:
		return fmt.Errorf("aiv1: rate_ttl_seconds must be 60..%d", MaxRateTTLSeconds)
	case s.RequestsPerMinute < 1 || s.RequestsPerMinute > 6000:
		return fmt.Errorf("aiv1: requests_per_minute must be 1..6000")
	}
	return nil
}

// SettingsRequest reads the settings.
type SettingsRequest struct{ Admin }

// SettingsSaveRequest replaces them. NewRate restarts the rate's clock even
// when the number did not change.
type SettingsSaveRequest struct {
	Admin
	Settings Settings `json:"settings"`
	NewRate  bool     `json:"new_rate"`
}

// Validate checks the request.
func (r SettingsSaveRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	return r.Settings.Validate()
}

// SettingsReply is the current settings.
type SettingsReply struct {
	Settings Settings `json:"settings"`
}

// UsageRequest asks for use by customer over the last Days days.
type UsageRequest struct {
	Admin
	Days  int `json:"days"`
	Limit int `json:"limit"`
}

// Validate checks the request.
func (r UsageRequest) Validate() error {
	if r.Days < 1 || r.Days > 366 || r.Limit < 1 || r.Limit > 200 {
		return fmt.Errorf("aiv1: days 1..366 and limit 1..200")
	}
	return r.Admin.Validate()
}

// CustomerUsage is one payer's totals.
type CustomerUsage struct {
	Payer       string `json:"payer"`
	Calls       int64  `json:"calls"`
	PriceNano   int64  `json:"price_nano"`
	CostNanoUSD int64  `json:"cost_nano_usd"`
	Usage       Usage  `json:"usage"`
}

// UsageReply is the list, largest spender first, with the platform's own loss
// and the number of holds whose captures disagree with the ledger.
type UsageReply struct {
	Customers   []CustomerUsage `json:"customers"`
	LostCalls   int64           `json:"lost_calls"`
	LostNanoUSD int64           `json:"lost_nano_usd"`
	Mismatches  int64           `json:"mismatches"`
}
