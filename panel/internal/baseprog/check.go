package baseprog

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/redisx"
)

// Probe is one cheap, read-only documented call with sample parameters. Want
// is the reply field that must hold something.
type Probe struct {
	Endpoint string
	Params   map[string]any
	Want     string
}

// Check is the result of the last probe an admin asked for. Reason is in the
// admin's language.
type Check struct {
	At     time.Time `json:"at"`
	OK     bool      `json:"ok"`
	Reason string    `json:"reason"`
}

func checkKey(service string) string { return "baseprog:check:" + service }

// ReadCheck returns the last result, nil when the service was never checked.
func ReadCheck(ctx context.Context, db Storage, service string) (*Check, error) {
	raw, err := db.Get(ctx, checkKey(service))
	if errors.Is(err, redisx.ErrNil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c Check
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// SaveCheck stores a result.
func SaveCheck(ctx context.Context, db Storage, service string, c Check) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return db.Set(ctx, checkKey(service), string(b), 0)
}

// RunProbe makes a documented service's probe call. An empty answer is a
// failure: the service is up but has nothing to give.
func RunProbe(ctx context.Context, gw *Gateway, d *ServiceDoc, now time.Time) Check {
	c := Check{At: now.UTC().Truncate(time.Second)}
	ep, ok := Find(d.Name, d.Probe.Endpoint)
	if !ok {
		c.Reason = Text("probe_undefined")
		return c
	}
	var body []byte
	if len(d.Probe.Params) > 0 {
		body, _ = json.Marshal(d.Probe.Params)
	}
	payload, err := BuildRequest(ep, url.Values{}, body)
	if err == nil {
		body, err = gw.Documented(ctx, d.Name, ep.Name, payload)
	}
	var call *CallError
	switch {
	case errors.As(err, &call):
		c.Reason = probeReason(call)
	case err != nil:
		c.Reason = Text("probe_unbuilt")
	case !holds(body, d.Probe.Want):
		c.Reason = Text("probe_empty")
	default:
		c.OK = true
	}
	return c
}

// probeReason says why in Persian; the upstream's own text is never shown.
func probeReason(e *CallError) string {
	switch {
	case strings.Contains(e.Detail, "not configured"):
		return Text("probe_not_configured")
	case e.Status == 400 || e.Status == 404:
		return Text("probe_refused")
	}
	return e.Message
}

// holds reports whether a reply's field has something in it.
func holds(body []byte, field string) bool {
	var reply map[string]any
	if json.Unmarshal(body, &reply) != nil {
		return false
	}
	switch v := reply[field].(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(v) != ""
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	}
	return true
}

// Facts is what decides whether a service can be switched on.
type Facts struct {
	Documented bool
	Discovery  bool // the service list could be read
	Instances  int
	Check      *Check
}

// Blocked is why nothing may be switched on, "" when it may. Switching off is
// never blocked.
func (f Facts) Blocked() string {
	switch {
	case !f.Discovery:
		return Text("list_down")
	case f.Instances == 0:
		return Text("silent")
	case f.Check != nil && !f.Check.OK:
		return Text("check_failed", "reason", f.Check.Reason)
	}
	return ""
}

// PublicBlocked is Blocked for the public switch: the public API serves only
// documented endpoints.
func (f Facts) PublicBlocked() string {
	if reason := f.Blocked(); reason != "" {
		return reason
	}
	if !f.Documented {
		return Text("undocumented")
	}
	return ""
}
