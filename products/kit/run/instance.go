package run

import (
	"fmt"
	"log/slog"
	"os"
	"runtime/debug"
	"strconv"
	"strings"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

// BotSettings is the part of PRODUCT_SETTINGS every Telegram product has.
// A product with more settings embeds it.
type BotSettings struct {
	BotToken string `json:"bot_token"`
}

// Token is the bot token, or a final configuration error when it is empty.
func (s BotSettings) Token() (string, error) {
	if strings.TrimSpace(s.BotToken) == "" {
		return "", Failf(productv1.ExitConfigInvalid, "settings: bot_token is required")
	}
	return s.BotToken, nil
}

// LimitMemory asks the runtime to collect before the container limit, unless
// the host chose its own with GOMEMLIMIT. Zero leaves the runtime alone.
func LimitMemory(bytes int64) {
	if bytes > 0 && os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(bytes)
	}
}

// LoadInstance reads PRODUCT_* and decodes the renter's settings into
// settings (nil: not read). Either failing is final: the same input will fail
// again.
func LoadInstance(log *slog.Logger, version string, settings any) (productv1.Instance, error) {
	inst, err := productv1.FromEnv()
	if err != nil {
		return inst, Fail(productv1.ExitConfigInvalid, fmt.Errorf("configuration: %w", err))
	}
	log.Info("starting", "instance", inst.Describe(), "version", version)
	if settings != nil {
		if err := inst.UnmarshalSettings(settings); err != nil {
			return inst, Fail(productv1.ExitConfigInvalid, fmt.Errorf("settings: %w", err))
		}
	}
	return inst, nil
}

// RequireEnv returns the variable, or a final configuration error naming it.
func RequireEnv(name string) (string, error) {
	v := os.Getenv(name)
	if v == "" {
		return "", Failf(productv1.ExitConfigInvalid, "configuration: %s is required", name)
	}
	return v, nil
}

// OwnerID is the renter's Telegram id. A product only a Telegram user can rent
// fails with ExitUnsupported for any other kind of owner.
func OwnerID(inst productv1.Instance) (int64, error) {
	id, err := TelegramOwner(inst.Owner)
	if err != nil {
		return 0, Fail(productv1.ExitUnsupported, fmt.Errorf("owner: %w", err))
	}
	return id, nil
}

// TelegramOwner reads the renter's Telegram id from "user:<id>".
func TelegramOwner(o productv1.Owner) (int64, error) {
	kind, id, ok := strings.Cut(string(o), ":")
	if !ok || kind != "user" {
		return 0, fmt.Errorf("owner %q is not a telegram user; this product can only be rented by one", o)
	}
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("owner %q does not carry a telegram id", o)
	}
	return n, nil
}

// PanelURL is the address of this instance's web panel behind the platform's
// redirect, or "" when it has none (no panel host, or no admin listener).
func PanelURL(inst productv1.Instance) string {
	if inst.PanelURL == "" || inst.AdminAddr == "" {
		return ""
	}
	return strings.TrimRight(inst.PanelURL, "/") + "/go/" + inst.InstanceID
}
