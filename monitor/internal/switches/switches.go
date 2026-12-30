// Package switches lists what of monitoring can be turned off. Keeping the
// history and scrubbing secrets have no switch.
package switches

import (
	"slices"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
)

// The keys. An alert kind's key is AlertKey of it.
const (
	Monitoring = "monitoring"
	Logs       = "logs"
	Digest     = "digest"
	// Bot is the group bot's commands and buttons; Check its /check.
	Bot   = "bot"
	Check = "check"
	// Test and Restart are the two buttons of a bot's card.
	Test    = "test"
	Restart = "restart"
)

// AlertKey is the switch of one kind of alert.
func AlertKey(kind string) string { return "alert." + kind }

// Keys lists every switch, in the order shown.
func Keys() []string {
	keys := []string{Monitoring, Logs, Digest, Bot, Check, Test, Restart}
	for _, k := range []string{"agent", "service", "failed", "restart", "error", "spike", "disk", "memory",
		"edge", "edge_key", "edge_cert", "edge_dns", "edge_exit", "edge_inbox", "edge_lost", "edge_full"} {
		keys = append(keys, AlertKey(k))
	}
	return keys
}

// Set is the switches as stored: a key not stored is on.
type Set map[string]bool

// On reports a switch.
func (s Set) On(key string) bool {
	on, stored := s[key]
	return !stored || on
}

// Known reports whether a key is a switch.
func Known(key string) bool { return slices.Contains(Keys(), key) }

// List is every switch with its state.
func (s Set) List() monitorv1.Settings {
	out := monitorv1.Settings{Switches: []monitorv1.Switch{}}
	for _, k := range Keys() {
		out.Switches = append(out.Switches, monitorv1.Switch{Key: k, On: s.On(k)})
	}
	return out
}
