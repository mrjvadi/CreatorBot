package inbox

import (
	"encoding/json"
	"log/slog"
	"maps"
	"os"
	"slices"
	"sync"
)

// maxHosts is far more bots than one edge serves.
const maxHosts = 4096

// hosts is what the edge remembers of the main server across restarts: which
// names are bots', and whether it takes payment calls at all.
type hosts struct {
	path string
	log  *slog.Logger

	mu    sync.Mutex
	Pay   bool            `json:"pay"`
	Names map[string]bool `json:"names"`
}

func openHosts(path string, log *slog.Logger) *hosts {
	h := &hosts{path: path, log: log}
	if raw, err := os.ReadFile(path); err == nil && json.Unmarshal(raw, h) != nil {
		log.Warn("the edge's list of bot names is unreadable and starts again")
	}
	if h.Names == nil {
		h.Names = map[string]bool{}
	}
	return h
}

func (h *hosts) add(name string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.Names[name] {
		return
	}
	if len(h.Names) >= maxHosts {
		clear(h.Names)
	}
	h.Names[name] = true
	h.save()
}

func (h *hosts) setPay(yes bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.Pay != yes {
		h.Pay = yes
		h.save()
	}
}

func (h *hosts) keeps(name string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.Pay && h.Names[name]
}

func (h *hosts) names() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Sorted(maps.Keys(h.Names))
}

// save is called with h.mu held.
func (h *hosts) save() {
	raw, err := json.Marshal(h)
	if err == nil {
		err = writeFile(h.path, raw)
	}
	if err != nil {
		h.log.Warn("the edge's list of bot names is not saved", "err", err)
	}
}
