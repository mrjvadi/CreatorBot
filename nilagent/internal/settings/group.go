package settings

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Group is what one group chat changes, set by its administrators or the panel.
type Group struct {
	Tone      string   `json:"tone"`
	Character string   `json:"character"`
	Language  string   `json:"language"`
	Rudeness  string   `json:"rudeness"`
	Aliases   []string `json:"aliases"`
	Topics    []string `json:"topics"`
	Rules     string   `json:"rules"`
	// Features holds only overrides; a group can switch a tool off.
	Features         map[string]bool `json:"features"`
	DailyLimit       int             `json:"daily_limit"`
	PersonDailyLimit int             `json:"person_daily_limit"`
	Context          bool            `json:"context"`
	Adapt            bool            `json:"adapt"`
}

// Adapted is what the model filled in about a group's talk: fixed words only,
// apart from a few short topics.
type Adapted struct {
	Language  string    `json:"language"`
	Tone      string    `json:"tone"`
	Length    string    `json:"length"`
	Topics    []string  `json:"topics"`
	UpdatedAt time.Time `json:"updated_at"`
}

// DefaultGroup is a group nobody has configured.
func DefaultGroup() Group {
	return Group{Aliases: []string{}, Topics: []string{}, Features: map[string]bool{}, DailyLimit: 200, PersonDailyLimit: 20,
		Context: true, Adapt: true}
}

// ToolNames are the switches a group may override.
func ToolNames() []string {
	return []string{"web_search", "open_page", "screenshot", "calculator", "files", "market_price", "news", "knowledge", "claim_check",
		"weather", "translate", "dictionary", "movies", "music", "hafez", "joke", "price_chart", "convert", "calendar", "world_time",
		"random", "poll", "image", "speech", "fetch_file",
		"requests", "group_requests", "reactions", "learned_answers",
		"more_button", "shared_answers", "refresh_button", "followups", "premium_emoji"}
}

// Clean trims texts and keeps lists and the map present.
func (g Group) Clean() Group {
	g.Character, g.Rules = strings.TrimSpace(g.Character), strings.TrimSpace(g.Rules)
	g.Aliases, g.Topics = words(g.Aliases), words(g.Topics)
	if g.Features == nil {
		g.Features = map[string]bool{}
	}
	return g
}

func words(in []string) []string {
	out := []string{}
	for _, w := range in {
		w = strings.Join(strings.Fields(w), " ")
		if w != "" && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

func length(v string, lo, hi int) bool {
	n := utf8.RuneCountInString(v)
	return n >= lo && n <= hi
}

func aliasesFit(list []string) bool {
	other := func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '‌' }
	return len(list) <= 5 && !slices.ContainsFunc(list, func(a string) bool { return !length(a, 2, 20) || strings.IndexFunc(a, other) >= 0 })
}

func topicsFit(list []string) bool {
	return len(list) <= 10 && !slices.ContainsFunc(list, func(t string) bool { return !length(t, 1, 40) })
}

// Validate reports the first field out of bounds as an *Invalid.
func (g Group) Validate() error {
	features := true
	for name := range g.Features {
		features = features && slices.Contains(ToolNames(), name)
	}
	limit := func(n int) bool { return n >= 0 && n <= 10_000 }
	for _, c := range []check{
		{slices.Contains([]string{"", "friendly", "formal", "witty", "brief"}, g.Tone), "settings.tone", "friendly, formal, witty, brief or empty"},
		{length(g.Character, 0, 1000), "settings.character", "at most 1000 characters"},
		{slices.Contains([]string{"", "auto", "fa", "en"}, g.Language), "settings.language", "auto, fa, en or empty"},
		{aliasesFit(g.Aliases), "settings.aliases", "at most 5 words of 2 to 20 letters"},
		{topicsFit(g.Topics), "settings.topics", "at most 10 topics of 40 characters"},
		{length(g.Rules, 0, 2000), "settings.rules", "at most 2000 characters"},
		{slices.Contains([]string{"", "calm", "witty", "sharp"}, g.Rudeness), "settings.rudeness", "calm, witty, sharp or empty"},
		{features, "settings.features", "unknown tool name"},
		{limit(g.DailyLimit), "settings.daily_limit", "0 to 10000"},
		{limit(g.PersonDailyLimit), "settings.person_daily_limit", "0 to 10000"},
	} {
		if !c.ok {
			return &Invalid{Field: c.field, Reason: c.reason}
		}
	}
	return nil
}

// In is the settings as they hold inside this group: its persona over the
// platform's, and only the tools both allow. A group has no memory and no
// reminders.
func (s Settings) In(g Group) Settings {
	p := &s.Persona
	if g.Tone != "" {
		p.Tone = g.Tone
	}
	if g.Language != "" {
		p.Language = g.Language
	}
	if g.Character != "" {
		p.Character = g.Character
	}
	if g.Rudeness != "" {
		p.Rudeness = g.Rudeness
	}
	f := &s.Features
	for name, have := range f.switches() {
		if on, set := g.Features[name]; set {
			*have = *have && on
		}
	}
	// Nothing of one person's is used or shown where others read.
	f.Memory, f.Reminders, f.LearnProfile, f.DailyBrief, f.FileLink = false, false, false, false, false
	return s
}

// switches are the tools a group may switch off, by their names.
func (f *Features) switches() map[string]*bool {
	return map[string]*bool{
		"web_search": &f.WebSearch, "open_page": &f.OpenPage, "screenshot": &f.Screenshot,
		"calculator": &f.Calculator, "files": &f.Files, "market_price": &f.MarketPrice,
		"news": &f.News, "knowledge": &f.Knowledge, "claim_check": &f.ClaimCheck,
		"weather": &f.Weather, "translate": &f.Translate, "dictionary": &f.Dictionary, "movies": &f.Movies, "music": &f.Music,
		"hafez": &f.Hafez, "joke": &f.Joke, "price_chart": &f.PriceChart, "convert": &f.Convert, "calendar": &f.Calendar,
		"world_time": &f.WorldTime, "random": &f.Random, "poll": &f.Poll, "image": &f.Image, "speech": &f.Speech,
		"transcribe": &f.Transcribe, "fetch_file": &f.FetchFile,
		"requests": &f.Requests, "group_requests": &f.GroupRequests, "reactions": &f.Reactions,
		"learned_answers": &f.LearnedAnswers, "more_button": &f.MoreButton, "shared_answers": &f.SharedAnswers,
		"refresh_button": &f.RefreshButton, "followups": &f.Followups, "premium_emoji": &f.PremiumEmoji,
	}
}

// Answers reports whether the agent speaks in the group chat id whose state is
// state.
func (s Settings) Answers(id int64, state string) bool {
	switch {
	case s.Groups.Mode == GroupsOff || state == "blocked":
		return false
	case s.Groups.Mode == GroupsAll:
		return true
	}
	return state == "approved" || slices.Contains(s.Groups.ChatIDs, id)
}
