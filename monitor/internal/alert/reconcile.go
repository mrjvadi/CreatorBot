package alert

import (
	"maps"

	"github.com/mrjvadi/monitor/internal/store"
)

// Changes is what has to happen to the stored alerts.
type Changes struct {
	Open   []Condition
	Change []store.Alert // with their new arguments
	Close  []store.Alert // with their outcome
}

// Reconcile compares the open alerts with what holds now. off says a kind is
// switched off: its alerts are neither opened nor touched.
func Reconcile(open []store.Alert, found Result, off func(kind string) bool, resolved map[string]bool) Changes {
	var out Changes
	byKey := map[string]store.Alert{}
	for _, a := range open {
		byKey[a.Key] = a
	}
	holding := map[string]bool{}
	for _, c := range found.Conditions {
		holding[c.Key] = true
		a, isOpen := byKey[c.Key]
		switch {
		case off(c.Kind):
		case !isOpen && !c.Keep:
			out.Open = append(out.Open, c)
		case isOpen && !maps.Equal(a.Args, c.Args):
			a.Args = c.Args
			out.Change = append(out.Change, a)
		}
	}
	for _, a := range open {
		if a.Kind == KindLogin || a.Kind == KindLoginFailed {
			continue // sign-in news: closed by the deliverer once told
		}
		if holding[a.Key] || off(a.Kind) || found.Held(a) {
			continue
		}
		a.Args = maps.Clone(a.Args)
		a.Args["outcome"] = outcome(a, resolved)
		out.Close = append(out.Close, a)
	}
	return out
}

func outcome(a store.Alert, resolved map[string]bool) string {
	if a.Kind != KindError && a.Kind != KindSpike {
		return OutcomeRecovered
	}
	if resolved[a.Args["id"]] {
		return OutcomeMarked
	}
	return OutcomeQuiet
}
