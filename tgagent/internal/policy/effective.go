package policy

import "strings"

// Layer is what one tag contributes to an account's policy. WriteAllow already
// includes the chat ids of the tag's groups. send_file_dirs does not exist
// here on purpose: it is never inherited.
type Layer struct {
	ID                     string
	Name                   string
	WriteAllow             []string
	Callers                []string
	MaxNewRecipientsPerDay int // 0 = not set by this tag
	FloodWaitCapSeconds    int // 0 = not set by this tag
}

// Source name for what the account's own policy contributes.
const SourceOwn = "own"

// Sources records where each part of an effective policy comes from: SourceOwn
// and/or tag ids, in order of first appearance.
type Sources struct {
	WriteAllow map[string][]string
	Callers    map[string][]string
	MaxNew     []string
	FloodCap   []string
}

// Result is an effective policy and its provenance.
type Result struct {
	Policy  Policy
	Sources Sources
}

func key(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func addSource(m map[string][]string, order *[]string, entry, src string) {
	k := key(entry)
	for _, e := range *order {
		if key(e) == k {
			for _, s := range m[e] {
				if s == src {
					return
				}
			}
			m[e] = append(m[e], src)
			return
		}
	}
	*order = append(*order, entry)
	m[entry] = []string{src}
}

// Effective is THE rule (TAGS.md T3), pure and used for every policy decision:
//
//   - write_allow and callers: the union of the account's own and every layer's,
//     without repeats (case-insensitive for write_allow). An account without a
//     write_allow of its own has the default ["me"], to which layers add; an
//     explicit empty list stays empty plus what layers add.
//   - max_new_recipients_per_day and flood_wait_cap_seconds: the account's own
//     value when it is set (> 0); otherwise the smallest value set by any layer
//     (the strictest wins; 0 means "not set"); otherwise unset, which the
//     accessors turn into the defaults.
//   - send_file_dirs: the account's own only.
//
// With no layers the result is own, untouched. Layers are applied in the order
// given, which only affects the order of entries and sources.
func Effective(own Policy, layers []Layer) Result {
	res := Result{Policy: own, Sources: Sources{
		WriteAllow: map[string][]string{}, Callers: map[string][]string{}, MaxNew: []string{}, FloodCap: []string{}}}
	var wOrder, cOrder []string
	for _, e := range own.entries() {
		addSource(res.Sources.WriteAllow, &wOrder, e, SourceOwn)
	}
	for _, c := range own.Callers {
		addSource(res.Sources.Callers, &cOrder, c, SourceOwn)
	}
	if own.MaxNewRecipientsPerDay > 0 {
		res.Sources.MaxNew = []string{SourceOwn}
	}
	if own.FloodWaitCapSeconds > 0 {
		res.Sources.FloodCap = []string{SourceOwn}
	}
	if len(layers) == 0 {
		return res
	}
	for _, l := range layers {
		for _, e := range l.WriteAllow {
			if strings.TrimSpace(e) != "" {
				addSource(res.Sources.WriteAllow, &wOrder, e, l.ID)
			}
		}
		for _, c := range l.Callers {
			if strings.TrimSpace(c) != "" {
				addSource(res.Sources.Callers, &cOrder, c, l.ID)
			}
		}
	}
	allow := make([]string, 0, len(wOrder))
	allow = append(allow, wOrder...)
	callers := make([]string, 0, len(cOrder))
	callers = append(callers, cOrder...)
	res.Policy.WriteAllow = &allow
	res.Policy.Callers = callers
	if own.MaxNewRecipientsPerDay <= 0 {
		res.Policy.MaxNewRecipientsPerDay, res.Sources.MaxNew = strictest(layers, func(l Layer) int { return l.MaxNewRecipientsPerDay })
	}
	if own.FloodWaitCapSeconds <= 0 {
		res.Policy.FloodWaitCapSeconds, res.Sources.FloodCap = strictest(layers, func(l Layer) int { return l.FloodWaitCapSeconds })
	}
	res.Policy.viaTags = true
	return res
}

func strictest(layers []Layer, get func(Layer) int) (int, []string) {
	best := 0
	src := []string{}
	for _, l := range layers {
		v := get(l)
		switch {
		case v <= 0:
		case best == 0 || v < best:
			best, src = v, []string{l.ID}
		case v == best:
			src = append(src, l.ID)
		}
	}
	return best, src
}
