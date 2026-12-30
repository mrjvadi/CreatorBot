package collect

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mrjvadi/monitor/internal/alert"
	"github.com/mrjvadi/monitor/internal/store"
)

const probeTimeout = 3 * time.Second

// Targets are the health addresses of the central services, by the name their
// container has without "cb-".
type Targets map[string]string

// ParseTargets reads "walletd=http://cb-walletd:8089/healthz,...".
func ParseTargets(raw string) (Targets, error) {
	out := Targets{}
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		name, addr, ok := strings.Cut(part, "=")
		u, err := url.Parse(addr)
		if !ok || name == "" || err != nil || u.Host == "" || u.User != nil || u.Scheme != "http" && u.Scheme != "https" {
			return nil, fmt.Errorf("HEALTH_TARGETS: the entry for %q is not name=http://host/path", name)
		}
		out[name] = addr
	}
	return out, nil
}

// Probe asks every central service whether it is well.
func (c *Collector) Probe(ctx context.Context, client *http.Client, targets Targets) error {
	forgotten, err := c.Store.Forgotten(ctx)
	if err != nil {
		return err
	}
	seen := make([]store.Seen, 0, len(targets))
	for name, addr := range targets {
		state := alert.StateRunning
		if !healthy(ctx, client, addr) {
			state = "down"
		}
		// A removed service stays unreported until it answers again.
		if forgotten[name] {
			if state != alert.StateRunning {
				continue
			}
			if err := c.Store.Unforget(ctx, name); err != nil {
				return err
			}
		}
		seen = append(seen, store.Seen{ID: "http:" + name, Kind: alert.ComponentProbe, Name: name, State: state})
	}
	return c.Store.See(ctx, c.Now(), seen)
}

func healthy(ctx context.Context, client *http.Client, addr string) bool {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return false
	}
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4<<10))
	return res.StatusCode == http.StatusOK
}
