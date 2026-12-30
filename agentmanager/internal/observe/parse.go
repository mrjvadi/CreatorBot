package observe

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/agentmanager/internal/scrub"
)

const (
	maxMessage = 300
	maxError   = 500
	maxCode    = 80
	maxStack   = 1500
	maxFrames  = 200 // lines looked at after a panic
)

var (
	// failing finds an error line in text that is not JSON: a Go crash,
	// Postgres, nats-server, or a text logger.
	failing = regexp.MustCompile(`(^panic:|^fatal error:|\bERROR:|\bFATAL:|\bPANIC:|\[ERR\]|\[FTL\]|level=ERROR).*`) //nolint:gochecknoglobals // compiled once
	crash   = regexp.MustCompile(`^(panic:|fatal error:)`)                                                           //nolint:gochecknoglobals // compiled once
)

// collector turns one container's lines into distinct events.
type collector struct {
	clean *scrub.Scrubber
	room  int
	byKey map[string]int
	list  []monitorv1.LogEvent

	// panicking is the index of the event still receiving stack lines, -1
	// when none.
	panicking, frames int
}

func newCollector(clean *scrub.Scrubber, room int) *collector {
	return &collector{clean: clean, room: room, byKey: map[string]int{}, panicking: -1}
}

func (c *collector) events() []monitorv1.LogEvent { return c.list }

// line takes one line. It reports false when the line is a new error and
// there is no room for it: the caller stops before it, so nothing is lost.
func (c *collector) line(at time.Time, raw []byte) bool {
	if len(raw) > 0 && raw[0] == '{' {
		c.panicking = -1
		e, ok := c.fromJSON(raw)
		return !ok || c.add(at, e) >= 0
	}
	text := string(raw)
	found := failing.FindString(text)
	if c.panicking >= 0 && found == "" {
		c.stackLine(text)
		return true
	}
	c.panicking = -1
	if found == "" {
		return true
	}
	e := monitorv1.LogEvent{Kind: monitorv1.EventError, Message: c.clean.Text(found, maxMessage)}
	if crash.MatchString(found) {
		e.Kind = monitorv1.EventPanic
	}
	i := c.add(at, e)
	if i >= 0 && e.Kind == monitorv1.EventPanic {
		c.panicking, c.frames = i, 0
	}
	return i >= 0
}

// fromJSON keeps only the message, error, code, panic and stack of a
// structured line: any other field may carry what a person typed, an id or a
// payload.
func (c *collector) fromJSON(raw []byte) (monitorv1.LogEvent, bool) {
	var doc map[string]json.RawMessage
	if json.Unmarshal(raw, &doc) != nil {
		return monitorv1.LogEvent{}, false
	}
	field := func(maxLen int, names ...string) string {
		for _, n := range names {
			v, ok := doc[n]
			if !ok {
				continue
			}
			var s string
			if json.Unmarshal(v, &s) != nil {
				s = string(v)
			}
			return c.clean.Text(s, maxLen)
		}
		return ""
	}
	level := strings.ToUpper(field(16, "level"))
	_, panicked := doc["panic"]
	if !panicked && !strings.HasPrefix(level, "ERROR") && level != "FATAL" {
		return monitorv1.LogEvent{}, false
	}
	e := monitorv1.LogEvent{
		Kind: monitorv1.EventError, Message: field(maxMessage, "msg", "message"),
		Error: field(maxError, "err", "error"), Code: field(maxCode, "code", "reason"),
	}
	if panicked {
		e.Kind, e.Error = monitorv1.EventPanic, field(maxError, "panic")
		var stack string
		if json.Unmarshal(doc["stack"], &stack) == nil {
			e.Stack = c.stack(stack)
		}
	}
	return e, true
}

// add counts an event and returns its index, or -1 when there is no room.
func (c *collector) add(at time.Time, e monitorv1.LogEvent) int {
	key := e.Kind + "\x00" + e.Message + "\x00" + e.Error + "\x00" + e.Code
	if i, ok := c.byKey[key]; ok {
		c.list[i].Count++
		c.list[i].Last = at
		return i
	}
	if len(c.list) >= c.room {
		return -1
	}
	e.Count, e.First, e.Last = 1, at, at
	c.byKey[key] = len(c.list)
	c.list = append(c.list, e)
	return len(c.list) - 1
}

func (c *collector) stackLine(text string) {
	if c.frames++; c.frames > maxFrames {
		c.panicking = -1
		return
	}
	e := &c.list[c.panicking]
	if f := c.frame(text); f != "" && len(e.Stack)+len(f) < maxStack {
		e.Stack += f + "\n"
	}
}

func (c *collector) stack(text string) string {
	var b strings.Builder
	for _, l := range strings.Split(text, "\n") {
		if f := c.frame(l); f != "" && b.Len()+len(f) < maxStack {
			b.WriteString(f + "\n")
		}
	}
	return b.String()
}

// frame keeps a function name or a file position from a Go stack trace and
// nothing else: argument words can hold data.
func (c *collector) frame(line string) string {
	switch {
	case strings.HasPrefix(line, "goroutine "):
		return c.clean.Text(line, 60)
	case strings.HasPrefix(line, "\t"):
		pos, _, _ := strings.Cut(strings.TrimSpace(line), " ")
		dir, file := filepath.Split(pos)
		return "  " + c.clean.Text(filepath.Join(filepath.Base(dir), file), 120)
	}
	if i := strings.LastIndexByte(line, '('); i > 0 && strings.HasSuffix(line, ")") {
		return c.clean.Text(line[:i], 200)
	}
	return ""
}
