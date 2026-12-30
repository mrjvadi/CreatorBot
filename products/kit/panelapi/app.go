package panelapi

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"time"

	"github.com/mrjvadi/platform-sdk-go/spa"

	"github.com/mrjvadi/products/kit/status"
)

// Mount builds the mux every product serves: api routes registered by the
// caller, anything else under /api/ a JSON 404, everything left the embedded
// single-page app from dir inside dist.
func Mount(dist fs.FS, dir string, routes func(*http.ServeMux)) (*http.ServeMux, error) {
	sub, err := fs.Sub(dist, dir)
	if err != nil {
		return nil, err
	}
	static, err := spa.New(sub)
	if err != nil {
		return nil, fmt.Errorf("panelapi: %w", err)
	}
	m := http.NewServeMux()
	routes(m)
	m.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { Fail(w, http.StatusNotFound, "no such endpoint") })
	m.Handle("/", static)
	return m, nil
}

// Dependency is something the status endpoint pings.
type Dependency struct {
	Name  string
	Check func(ctx context.Context) error
}

type depView struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// StatusHandler answers the bot's snapshot (when there is a collector and it
// has one) and the state of each dependency. A failing dependency reports
// only "unavailable", never its error text. Permission is the caller's.
func StatusHandler(c *status.Collector, deps []Dependency) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out := struct {
			Snapshot *status.Snapshot `json:"snapshot,omitempty"`
			Deps     []depView        `json:"deps"`
		}{Deps: []depView{}}
		if c != nil {
			if s, err := c.Snapshot(r.Context()); err == nil {
				out.Snapshot = &s
			}
		}
		for _, d := range deps {
			out.Deps = append(out.Deps, check(r.Context(), d))
		}
		Reply(w, http.StatusOK, out)
	}
}

func check(ctx context.Context, d Dependency) depView {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	v := depView{Name: d.Name, OK: true}
	if err := d.Check(ctx); err != nil {
		v.OK, v.Error = false, "unavailable"
	}
	return v
}
