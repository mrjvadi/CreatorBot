package adsv1

import (
	"errors"
	"slices"
	"strings"
	"time"
)

// Reports by id: every campaign, and every campaign on one bot or publisher
// chat, has a short id that opens its report. The id is a name, not a key: the
// service checks who is asking. The figures' JSON matches the report the
// products' own pages show.
const (
	SubjReports            = "svc.v1.ads.report.list"          // ReportsRequest → ReportList
	SubjReport             = "svc.v1.ads.report.get"           // ReportRequest → Report
	SubjReportUsers        = "svc.v1.ads.report.users"         // ReportUsersRequest → ReportUsers (operator)
	SubjReportShare        = "svc.v1.ads.report.share"         // ReportShare → Report
	SubjReportLimits       = "svc.v1.ads.report.limits"        // ReportRequest → ReportLimits
	SubjSaveReportLimits   = "svc.v1.ads.report.limits.save"   // SaveReportLimits → ReportLimits
	SubjReportSections     = "svc.v1.ads.report.sections"      // AdminRequest → ReportSections
	SubjSaveReportSections = "svc.v1.ads.report.sections.save" // SaveReportSections → ReportSections
)

// ReportSubjects lists every subject of this file.
func ReportSubjects() []string {
	return []string{SubjReports, SubjReport, SubjReportUsers, SubjReportShare,
		SubjReportLimits, SubjSaveReportLimits, SubjReportSections, SubjSaveReportSections}
}

// The parts of a report the operator can hide from advertisers and bot owners.
// A hidden part is not sent.
const (
	ShowTimes     = "times"
	ShowViewers   = "viewers"
	ShowMembers   = "members"
	ShowRemaining = "remaining"
	ShowLeft      = "left"
	ShowUsers     = "users"
	ShowUserTimes = "usertimes"
	ShowChart     = "chart"
)

// HideableSections are the parts with a tick. The list of people is not one:
// only an operator ever gets it.
func HideableSections() []string {
	return []string{ShowTimes, ShowViewers, ShowMembers, ShowRemaining, ShowLeft, ShowChart}
}

// Why a run ended.
const (
	EndMembers  = "members"
	EndViewers  = "viewers"
	EndTime     = "time"
	EndManual   = "manual"
	EndRemoved  = "removed"
	EndFinished = "finished" // a post's time on the channel is over
	EndNotSent  = "not_sent"
	EndBotLeft  = "bot_left"
)

// ReportsRequest lists reports. An operator sends no User. A User gets the
// campaigns they advertise, or with Instance the runs on that bot of theirs.
type ReportsRequest struct {
	Caller   Caller `json:"caller"`
	User     string `json:"user,omitempty"`
	Instance string `json:"instance,omitempty"`
	Campaign int64  `json:"campaign,omitempty"` // only this campaign's whole report
	Query    string `json:"query,omitempty"`    // report id or campaign title
	Offset   int    `json:"offset,omitempty"`
}

// ReportRow is one report in a list.
type ReportRow struct {
	ID        string    `json:"id"`
	Label     string    `json:"label"`
	Campaign  int64     `json:"campaign"`
	Instance  string    `json:"instance,omitempty"` // "" is the whole campaign
	Run       int       `json:"run"`                // 1, then one more each time it is started again
	Kind      string    `json:"kind"`               // join, view
	State     string    `json:"state"`              // running, waiting, ended
	EndReason string    `json:"end_reason,omitempty"`
	StartedAt time.Time `json:"started_at"`
}

// ReportPageSize bounds a page of rows and of people.
const ReportPageSize = 50

type ReportList struct {
	Items []ReportRow `json:"items"`
	Total int         `json:"total"`
}

// ReportRequest opens one report. Shared asks for the read-only copy, which
// works for anyone while sharing is on.
type ReportRequest struct {
	Caller Caller `json:"caller"`
	User   string `json:"user,omitempty"`
	ID     string `json:"id"`
	Shared bool   `json:"shared,omitempty"`
}

func (r ReportRequest) Validate() error {
	if r.ID == "" || len(r.ID) > 16 {
		return errors.New("adsv1: a report id is required")
	}
	if r.Shared && r.User != "" {
		return errors.New("adsv1: a shared report has no user")
	}
	return nil
}

// Report is one run as the asker may see it. A nil figure is hidden;
// Unavailable names what cannot be measured, which is not zero.
type Report struct {
	ID        string      `json:"id"`
	Label     string      `json:"label"`
	Campaign  int64       `json:"campaign"`
	Instance  string      `json:"instance,omitempty"`
	Kind      string      `json:"kind"`
	Run       int         `json:"run"`
	Closed    bool        `json:"closed"` // an earlier run: as it stood when the next began
	State     string      `json:"state"`
	EndReason string      `json:"end_reason,omitempty"`
	Shared    bool        `json:"shared"`
	CanShare  bool        `json:"can_share"`
	ShareURL  string      `json:"share_url,omitempty"`
	Outage    *ReportGap  `json:"outage,omitempty"`
	Gaps      []ReportGap `json:"gaps,omitempty"`

	Times       *ReportTimes     `json:"times,omitempty"`
	Viewers     *int             `json:"viewers,omitempty"`
	Shows       *int64           `json:"shows,omitempty"`
	Joined      *int             `json:"joined,omitempty"`
	StillIn     *int             `json:"still_in,omitempty"`
	Left        *int             `json:"left,omitempty"`
	Remaining   *ReportRemaining `json:"remaining,omitempty"`
	Chart       []ReportDay      `json:"chart,omitempty"`
	Users       bool             `json:"users"` // the list of people may be read
	Unavailable []string         `json:"unavailable,omitempty"`

	Post *ReportPost `json:"post,omitempty"` // a campaign in a publisher chat
	// Parts are the campaign's reports by bot and chat.
	Parts []ReportRow `json:"parts"`
}

// ReportGap is a time nobody could see the channel: the figures were only good
// up to ValidUntil until the re-check closed it.
type ReportGap struct {
	ValidUntil time.Time  `json:"valid_until"`
	FoundAt    time.Time  `json:"found_at"`
	ByUser     string     `json:"by_user,omitempty"` // operator only
	ReturnedAt *time.Time `json:"returned_at"`
	ClosedAt   *time.Time `json:"closed_at"`
	Total      int        `json:"total"`
	Done       int        `json:"done"`
}

type ReportTimes struct {
	StartedAt   time.Time  `json:"started_at"`
	CountedFrom time.Time  `json:"counted_from"`
	EndedAt     *time.Time `json:"ended_at"`
	StartAt     *time.Time `json:"start_at"`
	EndAt       *time.Time `json:"end_at"`
}

type ReportRemaining struct {
	Members *int `json:"members"`
	Viewers *int `json:"viewers"`
}

// ReportDay is one day of the chart, Tehran time.
type ReportDay struct {
	Day    string `json:"day"`
	Views  int    `json:"views"`
	Joined int    `json:"joined"`
	Left   int    `json:"left"`
}

// ReportPost is the banner in one publisher chat, as it was sent. Telegram
// does not give a post's views, so there is no such figure.
type ReportPost struct {
	State     string     `json:"state"` // pending, asking, posted, removed, skipped
	Reason    string     `json:"reason,omitempty"`
	Chat      string     `json:"chat"`
	Text      string     `json:"text"`
	Photo     string     `json:"photo,omitempty"` // creative image id
	Link      string     `json:"link,omitempty"`  // the message, for a public chat
	PlannedAt time.Time  `json:"planned_at"`
	SentAt    *time.Time `json:"sent_at"`
	RemovedAt *time.Time `json:"removed_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	Sends     int        `json:"sends"`
	// Seconds is how long it is known to have been up; LostAt is when the
	// posting bot lost the chat, after which nothing is known.
	Seconds   int64      `json:"seconds"`
	Remaining int64      `json:"remaining_seconds"`
	LostAt    *time.Time `json:"lost_at"`
}

type ReportUsersRequest struct {
	Caller Caller `json:"caller"`
	ID     string `json:"id"`
	Query  string `json:"query,omitempty"` // user id
	Offset int    `json:"offset,omitempty"`
	All    bool   `json:"all,omitempty"` // for the CSV: up to ReportExportMax
}

// ReportExportMax bounds one CSV export, so a reply fits in a message.
const ReportExportMax = 5000

// ReportStay is one stay of one person; a rejoin is a row of its own.
type ReportStay struct {
	UserID     int64      `json:"user_id"`
	JoinedAt   time.Time  `json:"joined_at"`
	LeftAt     *time.Time `json:"left_at"`
	LeftApprox bool       `json:"left_approx,omitempty"`
	Seconds    int64      `json:"seconds"` // as paid: counted_stays
	Source     string     `json:"source"`
	Void       string     `json:"void,omitempty"`
	In         bool       `json:"in"`
}

type ReportUsers struct {
	Items []ReportStay `json:"items"`
	Total int          `json:"total"`
}

type ReportShare struct {
	Caller Caller `json:"caller"`
	User   string `json:"user,omitempty"`
	ID     string `json:"id"`
	On     bool   `json:"on"`
	By     string `json:"by"` // for the audit
}

// ReportLimits are the caps of a campaign's run; zero or nil is no cap. The
// first one reached ends it. Money is not touched: time already counted is
// still paid, and the advertiser takes the rest back by ending the campaign.
// Saving on an ended campaign starts it again as a new run.
type ReportLimits struct {
	MaxMembers int        `json:"max_members"`
	MaxViewers int        `json:"max_viewers"`
	StartAt    *time.Time `json:"start_at"`
	EndAt      *time.Time `json:"end_at"`
	EndedAt    *time.Time `json:"ended_at"`
	EndReason  string     `json:"end_reason,omitempty"`
	ReportID   string     `json:"report_id,omitempty"` // the new run's, after starting again
}

type SaveReportLimits struct {
	Caller Caller       `json:"caller"`
	User   string       `json:"user,omitempty"`
	ID     string       `json:"id"`
	Limits ReportLimits `json:"limits"`
	By     string       `json:"by"`
}

func (r SaveReportLimits) Validate() error {
	l := r.Limits
	switch {
	case r.ID == "" || strings.TrimSpace(r.By) == "":
		return errors.New("adsv1: id and by are required")
	case l.MaxMembers < 0 || l.MaxViewers < 0 || l.MaxMembers > 1e9 || l.MaxViewers > 1e9:
		return errors.New("adsv1: a cap is between 0 and a billion")
	case l.StartAt != nil && l.EndAt != nil && !l.EndAt.After(*l.StartAt):
		return errors.New("adsv1: the end is after the start")
	}
	return nil
}

// ReportSections are the parts hidden from advertisers and bot owners.
type ReportSections struct {
	Hidden []string `json:"hidden"`
}

type SaveReportSections struct {
	Caller Caller   `json:"caller"`
	Hidden []string `json:"hidden"`
	By     string   `json:"by"`
}

func (r SaveReportSections) Validate() error {
	for _, s := range r.Hidden {
		if !slices.Contains(HideableSections(), s) {
			return errors.New("adsv1: unknown report section")
		}
	}
	if strings.TrimSpace(r.By) == "" {
		return errors.New("adsv1: by is required")
	}
	return nil
}
