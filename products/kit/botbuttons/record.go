package botbuttons

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Recorder is a bot's coverage test: it stands where the Applier stands and
// notes every keyboard the bot builds, so a button that is not declared, and a
// declared one that is never built, both fail.
type Recorder struct {
	applier *Applier

	mu    sync.Mutex
	built map[string]bool // "screen/key"
	bad   map[string]bool
}

// NewRecorder watches a bot that declares set.
func NewRecorder(set Set, o Options) (*Recorder, error) {
	a, err := New(set, nil, o)
	if err != nil {
		return nil, err
	}
	r := &Recorder{applier: a, built: map[string]bool{}, bad: map[string]bool{}}
	a.Observe = r.observe
	return r, nil
}

// Arrange is botkit.Sender.Arrange; it changes nothing.
func (r *Recorder) Arrange(ctx context.Context, screen string, rows [][]tg.InlineKeyboardButton) [][]tg.InlineKeyboardButton {
	r.applier.Arrange(ctx, screen, rows)
	return rows
}

func (r *Recorder) observe(screen string, keys []string, buttons []tg.InlineKeyboardButton) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sc, ok := r.applier.set.Screen(screen)
	if !ok {
		var labels []string
		for _, b := range buttons {
			labels = append(labels, b.Text+" ["+b.CallbackData+"]")
		}
		r.bad[fmt.Sprintf("a keyboard of no declared screen %q: %q", screen, labels)] = true
		return
	}
	list := slices.ContainsFunc(sc.Rows, func(row []Button) bool {
		return slices.ContainsFunc(row, func(b Button) bool { return b.List })
	})
	for i, key := range keys {
		switch {
		case key != "":
			r.built[screen+"/"+key] = true
		case !list:
			r.bad[fmt.Sprintf("screen %q: a button that is not declared: %q [%s]", screen, buttons[i].Text, buttons[i].CallbackData)] = true
		}
	}
}

// Undeclared lists what the bot built that the declaration does not have.
func (r *Recorder) Undeclared() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Sorted(maps.Keys(r.bad))
}

// Unbuilt lists what is declared and was never built.
func (r *Recorder) Unbuilt() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, sc := range r.applier.set.Screens {
		for _, row := range sc.Rows {
			for _, b := range row {
				if id := sc.ID + "/" + b.Key; !b.List && !r.built[id] {
					out = append(out, "declared and never built: "+id)
				}
			}
		}
	}
	return out
}
