package monitorv1

import (
	"fmt"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
)

// Operations of monitord, asked by the operator panel only. Every request
// carries the caller's service key; a command also names the operator it is
// asked for. Queries are safe to retry. Commands set a state, so repeating one
// changes nothing more (mute restarts its own period).
const (
	SubjOverview      = "svc.v1.monitor.overview"       // Request → Overview
	SubjErrors        = "svc.v1.monitor.errors"         // ListErrors → ErrorList
	SubjError         = "svc.v1.monitor.error"          // ErrorRef → ErrorDetail
	SubjErrorResolve  = "svc.v1.monitor.error.resolve"  // ErrorRef (operator) → ErrorGroup
	SubjBot           = "svc.v1.monitor.bot"            // BotRef → Bot
	SubjAlerts        = "svc.v1.monitor.alerts"         // ListAlerts → AlertList
	SubjAlertAck      = "svc.v1.monitor.alert.ack"      // AlertRef (operator) → Alert
	SubjAlertMute     = "svc.v1.monitor.alert.mute"     // MuteAlert → Alert
	SubjRecipients    = "svc.v1.monitor.recipients"     // Request → Recipients
	SubjRecipientsSet = "svc.v1.monitor.recipients.set" // SetRecipients → Recipients
	SubjSettings      = "svc.v1.monitor.settings"       // Request → Settings
	SubjSettingsSet   = "svc.v1.monitor.settings.set"   // SetSetting → Settings
	SubjForget        = "svc.v1.monitor.forget"         // Forget (operator) → Forgotten
	SubjActions       = "svc.v1.monitor.actions"        // ListActions → ActionList
	// SubjLogin is in login.go: the panel reports every sign-in outcome.
)

// Queue is monitord's queue group.
const Queue = "monitor-workers"

// AllSubjects lists every operation.
func AllSubjects() []string {
	return []string{
		SubjOverview, SubjErrors, SubjError, SubjErrorResolve, SubjBot, SubjAlerts,
		SubjAlertAck, SubjAlertMute, SubjRecipients, SubjRecipientsSet, SubjSettings, SubjSettingsSet,
		SubjForget, SubjActions, SubjLogin,
	}
}

// MaxPage bounds one page of a list.
const MaxPage = 100

// Request is a query with no argument.
type Request struct {
	Caller agentv1.Caller `json:"caller"`
}

// Component is a central service or a customer's bot as last seen.
type Component struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	Name    string    `json:"name"`
	Server  string    `json:"server,omitempty"`
	Product string    `json:"product,omitempty"`
	Version string    `json:"version,omitempty"`
	State   string    `json:"state"`
	Reason  string    `json:"reason,omitempty"`
	Since   time.Time `json:"since"`
	SeenAt  time.Time `json:"seen_at"`
}

// Server is one agent's host.
type Server struct {
	Server         string    `json:"server"`
	LastHeartbeat  time.Time `json:"last_heartbeat"`
	Silent         bool      `json:"silent"`
	MemTotalMB     int64     `json:"mem_total_mb,omitempty"`
	MemAvailableMB int64     `json:"mem_available_mb,omitempty"`
	Disk           Disk      `json:"disk"`
}

// Overview is the live state.
type Overview struct {
	At         time.Time   `json:"at"`
	Servers    []Server    `json:"servers"`
	Components []Component `json:"components"`
	OpenAlerts int         `json:"open_alerts"`
	OpenErrors int         `json:"open_errors"`
}

// ErrorStatus filters the error list.
type ErrorStatus string

// The values of ErrorStatus. Empty means open.
const (
	ErrorsOpen     ErrorStatus = "open"
	ErrorsResolved ErrorStatus = "resolved"
	ErrorsAll      ErrorStatus = "all"
)

// ListErrors asks for one page of error groups, newest first.
type ListErrors struct {
	Caller agentv1.Caller `json:"caller"`
	Status ErrorStatus    `json:"status,omitempty"`
	Source string         `json:"source,omitempty"`
	Limit  int            `json:"limit,omitempty"`
	Offset int            `json:"offset,omitempty"`
}

// ErrorGroup is one distinct error.
type ErrorGroup struct {
	ID     int64  `json:"id"`
	Source string `json:"source"`
	// Kind is error or panic as the service logged it, or exit for a container
	// the engine had to start again.
	Kind       string    `json:"kind"`
	Message    string    `json:"message"`
	Error      string    `json:"error,omitempty"`
	Code       string    `json:"code,omitempty"`
	Count      int64     `json:"count"`
	FirstAt    time.Time `json:"first_at"`
	LastAt     time.Time `json:"last_at"`
	ResolvedAt time.Time `json:"resolved_at,omitzero"`
	Reopened   int       `json:"reopened,omitempty"`
	Versions   []string  `json:"versions"`
	Bots       int       `json:"bots"`
}

// ErrorList is one page.
type ErrorList struct {
	Items []ErrorGroup `json:"items"`
	Total int          `json:"total"`
}

// ErrorRef names one error group.
type ErrorRef struct {
	Caller   agentv1.Caller `json:"caller"`
	ID       int64          `json:"id"`
	Operator string         `json:"operator,omitempty"`
}

// ErrorSample is one occurrence, scrubbed.
type ErrorSample struct {
	At        time.Time `json:"at"`
	Component string    `json:"component"`
	Version   string    `json:"version,omitempty"`
	Error     string    `json:"error,omitempty"`
	Stack     string    `json:"stack,omitempty"`
}

// ErrorSource is how often one component hit a group.
type ErrorSource struct {
	Component string `json:"component"`
	Count     int64  `json:"count"`
}

// ErrorDetail is one group with its samples.
type ErrorDetail struct {
	ErrorGroup
	Samples []ErrorSample `json:"samples"`
	Sources []ErrorSource `json:"sources"`
}

// BotRef names a customer's instance.
type BotRef struct {
	Caller   agentv1.Caller `json:"caller"`
	Instance string         `json:"instance"`
}

// Bot is one instance's monitoring page.
type Bot struct {
	Component Component    `json:"component"`
	Errors    []ErrorGroup `json:"errors"`
	// Users is absent when nothing tells it; it is never zero for unknown.
	Users *int `json:"users,omitempty"`
}

// ListAlerts asks for one page of alerts, newest first.
type ListAlerts struct {
	Caller   agentv1.Caller `json:"caller"`
	OpenOnly bool           `json:"open_only,omitempty"`
	Limit    int            `json:"limit,omitempty"`
	Offset   int            `json:"offset,omitempty"`
}

// Severity of an alert.
type Severity string

// The severities.
const (
	SeverityUrgent    Severity = "urgent"
	SeverityImportant Severity = "important"
)

// Alert is one problem, open or over.
type Alert struct {
	ID         int64             `json:"id"`
	Kind       string            `json:"kind"`
	Severity   Severity          `json:"severity"`
	Args       map[string]string `json:"args"`
	OpenedAt   time.Time         `json:"opened_at"`
	UpdatedAt  time.Time         `json:"updated_at"`
	ResolvedAt time.Time         `json:"resolved_at,omitzero"`
	AckedBy    string            `json:"acked_by,omitempty"`
	MutedUntil time.Time         `json:"muted_until,omitzero"`
}

// AlertList is one page.
type AlertList struct {
	Items []Alert `json:"items"`
	Total int     `json:"total"`
}

// AlertRef names one alert.
type AlertRef struct {
	Caller   agentv1.Caller `json:"caller"`
	ID       int64          `json:"id"`
	Operator string         `json:"operator"`
}

// MuteAlert silences new messages about an alert's problem for a while.
type MuteAlert struct {
	AlertRef
	// Hours is 1, 8 or 24; 0 lifts the mute.
	Hours int `json:"hours"`
}

// Validate checks the period.
func (m MuteAlert) Validate() error {
	switch m.Hours {
	case 0, 1, 8, 24:
		return nil
	}
	return fmt.Errorf("monitorv1: hours must be 0, 1, 8 or 24")
}

// Recipients is who gets alerts and who may use the group bot. The owner is
// always allowed and is not listed.
type Recipients struct {
	Chats   []int64 `json:"chats"`
	Allowed []int64 `json:"allowed"`
}

// SetRecipients replaces both lists.
type SetRecipients struct {
	Caller   agentv1.Caller `json:"caller"`
	Operator string         `json:"operator"`
	Recipients
}

// Settings is every switch and its state.
type Settings struct {
	Switches []Switch `json:"switches"`
}

// Switch is one feature of monitoring.
type Switch struct {
	Key string `json:"key"`
	On  bool   `json:"on"`
}

// SetSetting turns one switch.
type SetSetting struct {
	Caller   agentv1.Caller `json:"caller"`
	Operator string         `json:"operator"`
	Key      string         `json:"key"`
	On       bool           `json:"on"`
}

// Forget drops a central service an operator removed on purpose. It is refused
// (failed_precondition) while the service is still there; its history stays.
type Forget struct {
	Caller   agentv1.Caller `json:"caller"`
	Operator string         `json:"operator"`
	Name     string         `json:"name"`
}

// Forgotten names the service that was dropped.
type Forgotten struct {
	Name string `json:"name"`
}

// ListActions asks for one page of what people did with the group bot, newest
// first.
type ListActions struct {
	Caller agentv1.Caller `json:"caller"`
	Limit  int            `json:"limit,omitempty"`
	Offset int            `json:"offset,omitempty"`
}

// Action is one command or button of an allowed person.
type Action struct {
	At     time.Time `json:"at"`
	UserID int64     `json:"user_id"`
	User   string    `json:"user,omitempty"`
	Action string    `json:"action"`
	Target string    `json:"target,omitempty"`
	Result string    `json:"result"`
}

// ActionList is one page; More says there are older ones.
type ActionList struct {
	Items []Action `json:"items"`
	More  bool     `json:"more"`
}
