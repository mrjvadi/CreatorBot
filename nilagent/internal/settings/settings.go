// Package settings is what the operator chooses about the agent: its
// personality, who may talk to it and what it may do. It is pure.
package settings

import (
	"strings"
	"unicode/utf8"
)

// Access modes.
const (
	ModeOwner    = "owner"
	ModeList     = "list"
	ModeEveryone = "everyone"
)

// Settings is the one versioned document the panel reads and writes.
type Settings struct {
	Version   int64     `json:"version"`
	Active    bool      `json:"active"`
	Model     string    `json:"model"`
	Persona   Persona   `json:"persona"`
	Access    Access    `json:"access"`
	Groups    Groups    `json:"groups"`
	Features  Features  `json:"features"`
	Limits    Limits    `json:"limits"`
	Knowledge Knowledge `json:"knowledge"`
	Downloads Downloads `json:"downloads"`
}

// Knowledge is how the bank keeps itself up to date.
type Knowledge struct {
	Refresh bool `json:"refresh"`
	// DailyRefreshCalls bounds the model calls refreshing may make in a day.
	DailyRefreshCalls int `json:"daily_refresh_calls"`
}

// Persona is who the agent is.
type Persona struct {
	Rules         string `json:"rules"`
	LearningGuide string `json:"learning_guide"`
	ReviewGuide   string `json:"review_guide"`
	Name          string `json:"name"`
	Character     string `json:"character"`
	Tone          string `json:"tone"`
	Language      string `json:"language"`
	Greeting      string `json:"greeting"`
	// Rudeness is how rudeness is answered: calm, witty or sharp.
	Rudeness string `json:"rudeness"`
}

// Access is who gets an answer and how many a day.
type Access struct {
	Mode       string `json:"mode"`
	DailyLimit int    `json:"daily_limit"`
	// FiveHourLimit is per person across private and group chats; 0 disables it.
	FiveHourLimit int `json:"five_hour_limit"`
}

// Group modes.
const (
	GroupsOff      = "off"
	GroupsApproved = "approved"
	GroupsAll      = "all"
)

// Groups are the group chats the agent answers in. Enabled is Mode != off, kept
// for the version 1 panel; ChatIDs are groups approved by hand.
type Groups struct {
	Mode    string  `json:"mode"`
	Enabled bool    `json:"enabled"`
	ChatIDs []int64 `json:"chat_ids"`
	// DailyLimit is the answers a day in all groups together; 0 is none.
	DailyLimit int `json:"daily_limit"`
}

// Features are the switches of the tools.
type Features struct {
	WebSearch  bool `json:"web_search"`
	OpenPage   bool `json:"open_page"`
	Screenshot bool `json:"screenshot"`
	Memory     bool `json:"memory"`
	Reminders  bool `json:"reminders"`
	Calculator bool `json:"calculator"`
	Files      bool `json:"files"`

	MarketPrice  bool `json:"market_price"`
	LearnProfile bool `json:"learn_profile"`
	News         bool `json:"news"`
	DailyBrief   bool `json:"daily_brief"`
	Knowledge    bool `json:"knowledge"`
	ClaimCheck   bool `json:"claim_check"`

	Weather    bool `json:"weather"`
	Translate  bool `json:"translate"`
	Dictionary bool `json:"dictionary"`
	Movies     bool `json:"movies"`
	Music      bool `json:"music"`
	Hafez      bool `json:"hafez"`
	Joke       bool `json:"joke"`
	PriceChart bool `json:"price_chart"`
	Convert    bool `json:"convert"`
	Calendar   bool `json:"calendar"`
	WorldTime  bool `json:"world_time"`
	Random     bool `json:"random"`
	Poll       bool `json:"poll"`
	Image      bool `json:"image"`
	Speech     bool `json:"speech"`
	Transcribe bool `json:"transcribe"`
	// FetchFile brings a link's file into the chat, FileLink makes a public
	// link of a file.
	FetchFile bool `json:"fetch_file"`
	FileLink  bool `json:"file_link"`
	// RichAnswers lays answers out with Telegram's rich messages.
	RichAnswers bool `json:"rich_answers"`
	// Requests are the standing wishes of people, GroupRequests those of a
	// whole group, Reactions the emoji put on a message for one of them.
	Requests      bool `json:"requests"`
	GroupRequests bool `json:"group_requests"`
	Reactions     bool `json:"reactions"`
	// LearnedAnswers answers from memory what the model was asked once.
	LearnedAnswers bool `json:"learned_answers"`
	// MoreButton puts details behind a button, SharedAnswers gives one answer to
	// everybody while it holds, RefreshButton runs it anew, Followups offers the
	// likely next questions, PremiumEmoji writes custom emoji.
	MoreButton    bool `json:"more_button"`
	SharedAnswers bool `json:"shared_answers"`
	RefreshButton bool `json:"refresh_button"`
	Followups     bool `json:"followups"`
	PremiumEmoji  bool `json:"premium_emoji"`
	// Management lets an owner read and change the platform by asking, through
	// nilopsd (SPEC-4). Off until someone turns it on.
	Management bool `json:"management"`
	// OwnButtons sends the buttons an operator added to the fixed menus.
	OwnButtons bool `json:"own_buttons"`
}

// Limits bound a run and how long talk is kept.
type Limits struct {
	MaxSteps    int `json:"max_steps"`
	HistoryDays int `json:"history_days"`
	// DailyLearning bounds the model calls a day that teach the memory; 0 is
	// none.
	DailyLearning int `json:"daily_learning"`
}

const defaultCharacter = "A warm, sharp and honest companion. Says when it does not know, never invents facts, and gives the source for what it claims."

// Default is the state nobody has chosen; model is the configured first model.
func Default(model string) Settings {
	return Settings{
		Active: true, Model: model,
		Persona: Persona{Name: NameFA, Character: defaultCharacter, Tone: "friendly", Language: "auto", Rudeness: "sharp"},
		Access:  Access{Mode: ModeOwner, DailyLimit: 100},
		Groups:  Groups{Mode: GroupsAll, Enabled: true, ChatIDs: []int64{}, DailyLimit: 3000},
		Features: Features{WebSearch: true, OpenPage: true, Screenshot: true, Memory: true,
			Reminders: true, Calculator: true, Files: true, MarketPrice: true,
			LearnProfile: true, News: true, DailyBrief: true, Knowledge: true, ClaimCheck: true,
			Weather: true, Translate: true, Dictionary: true, Movies: true, Music: true, Hafez: true, Joke: true, PriceChart: true,
			Convert: true, Calendar: true, WorldTime: true, Random: true, Poll: true, Image: true, Speech: true, Transcribe: true,
			FetchFile: true, FileLink: true, RichAnswers: true,
			Requests: true, GroupRequests: true, Reactions: true, LearnedAnswers: true,
			MoreButton: true, SharedAnswers: true, RefreshButton: true, Followups: true, PremiumEmoji: true, OwnButtons: true},
		Downloads: DefaultDownloads(),
		Limits:    Limits{MaxSteps: 8, HistoryDays: 30, DailyLearning: 200},
		Knowledge: Knowledge{Refresh: true, DailyRefreshCalls: 200},
	}
}

// Invalid names the first field that cannot be stored.
type Invalid struct{ Field, Reason string }

func (e *Invalid) Error() string { return e.Field + ": " + e.Reason }

// Clean trims the texts and keeps the list of groups a list.
func (s Settings) Clean() Settings {
	s.Model = strings.TrimSpace(s.Model)
	p := &s.Persona
	p.Rules, p.LearningGuide, p.ReviewGuide = strings.TrimSpace(p.Rules), strings.TrimSpace(p.LearningGuide), strings.TrimSpace(p.ReviewGuide)
	p.Name, p.Character, p.Greeting = strings.TrimSpace(p.Name), strings.TrimSpace(p.Character), strings.TrimSpace(p.Greeting)
	s.Groups.Enabled = s.Groups.Mode != GroupsOff
	if s.Groups.ChatIDs == nil {
		s.Groups.ChatIDs = []int64{}
	}
	return s
}

// Validate reports the first field out of bounds as an *Invalid.
func (s Settings) Validate() error {
	for _, c := range append(s.checks(), s.Downloads.checks()...) {
		if !c.ok {
			return &Invalid{Field: c.field, Reason: c.reason}
		}
	}
	return nil
}

type check struct {
	ok            bool
	field, reason string
}

func (s Settings) checks() []check {
	length := func(v string, lo, hi int) bool {
		n := utf8.RuneCountInString(v)
		return n >= lo && n <= hi
	}
	oneOf := func(v string, list ...string) bool {
		for _, l := range list {
			if v == l {
				return true
			}
		}
		return false
	}
	chats := len(s.Groups.ChatIDs) <= 50
	for _, id := range s.Groups.ChatIDs {
		chats = chats && id < 0
	}
	p := s.Persona
	return append([]check{
		{length(s.Model, 1, 200) && !strings.ContainsAny(s.Model, " \n\t"), "model", "a model id of 1 to 200 characters"},
		{length(p.Name, 1, 40) && !strings.ContainsAny(p.Name, "\n<>"), "persona.name", "1 to 40 characters on one line"},
		{length(p.Rules, 0, 2000), "persona.rules", "at most 2000 characters"},
		{length(p.LearningGuide, 0, 2000), "persona.learning_guide", "at most 2000 characters"},
		{length(p.ReviewGuide, 0, 2000), "persona.review_guide", "at most 2000 characters"},
		{length(p.Character, 0, 2000), "persona.character", "at most 2000 characters"},
		{oneOf(p.Tone, "friendly", "formal", "witty", "brief"), "persona.tone", "friendly, formal, witty or brief"},
		{oneOf(p.Language, "auto", "fa", "en"), "persona.language", "auto, fa or en"},
		{length(p.Greeting, 0, 1000), "persona.greeting", "at most 1000 characters"},
		{oneOf(p.Rudeness, "calm", "witty", "sharp"), "persona.rudeness", "calm, witty or sharp"},
		{oneOf(s.Access.Mode, ModeOwner, ModeList, ModeEveryone), "access.mode", "owner, list or everyone"},
		{s.Access.FiveHourLimit >= 0 && s.Access.FiveHourLimit <= 100_000, "access.five_hour_limit", "0 to 100000"},
		{s.Access.DailyLimit >= 0 && s.Access.DailyLimit <= 100_000, "access.daily_limit", "0 to 100000"},
		{oneOf(s.Groups.Mode, GroupsOff, GroupsApproved, GroupsAll), "groups.mode", "off, approved or all"},
		{chats, "groups.chat_ids", "at most 50 group ids, which are negative numbers"},
		{s.Groups.DailyLimit >= 0 && s.Groups.DailyLimit <= 100_000, "groups.daily_limit", "0 to 100000"},
	}, s.bounds()...)
}

func (s Settings) bounds() []check {
	return []check{
		{s.Knowledge.DailyRefreshCalls >= 0 && s.Knowledge.DailyRefreshCalls <= 2000, "knowledge.daily_refresh_calls", "0 to 2000"},
		{s.Limits.MaxSteps >= 1 && s.Limits.MaxSteps <= 20, "limits.max_steps", "1 to 20"},
		{s.Limits.HistoryDays >= 1 && s.Limits.HistoryDays <= 365, "limits.history_days", "1 to 365"},
		{s.Limits.DailyLearning >= 0 && s.Limits.DailyLearning <= 5000, "limits.daily_learning", "0 to 5000"},
	}
}

// Who is the facts about a sender that decide whether to answer.
type Who struct {
	Admin, Allowed, Blocked bool
}

// Admits reports whether w gets an answer. An admin always does; a block
// beats the mode.
func (a Access) Admits(w Who) bool {
	switch {
	case w.Admin:
		return true
	case w.Blocked:
		return false
	case a.Mode == ModeEveryone:
		return true
	}
	return a.Mode == ModeList && w.Allowed
}
