package observe_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/agentmanager/internal/auth"
	"github.com/mrjvadi/agentmanager/internal/docker"
	"github.com/mrjvadi/agentmanager/internal/observe"
)

const (
	secret   = "test-master-secret"
	instance = "inst-0123456789abcdef01234567"
)

var t0 = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

type box struct {
	name   string
	labels map[string]string
	env    []string
	lines  []line
}

type line struct {
	at   time.Time
	text string
}

// daemon is a Docker engine just big enough to be observed. It records every
// path it was asked for.
type daemon struct {
	mu          sync.Mutex
	boxes       []*box
	asked       []string
	ignoreLabel bool // answers a filtered list with everything
}

func (d *daemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v1.44")
	d.asked = append(d.asked, r.Method+" "+path)
	if path == "/containers/json" {
		d.list(w, r)
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	i := slices.IndexFunc(d.boxes, func(b *box) bool { return len(parts) == 3 && b.name == parts[1] })
	if i < 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	b := d.boxes[i]
	switch parts[2] {
	case "json":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Id": b.name, "Name": "/" + b.name, "Config": map[string]any{"Labels": b.labels, "Env": b.env},
			"State": map[string]any{"Status": "running"}, "RestartCount": 2,
		})
	case "logs":
		since, _ := strconv.ParseFloat(r.URL.Query().Get("since"), 64)
		for _, l := range b.lines {
			if float64(l.at.Unix()) < float64(int64(since)) {
				continue
			}
			payload := l.at.Format(time.RFC3339Nano) + " " + l.text + "\n"
			header := make([]byte, 8)
			header[0] = 1
			binary.BigEndian.PutUint32(header[4:], uint32(len(payload)))
			_, _ = w.Write(header)
			_, _ = io.WriteString(w, payload)
		}
	}
}

func (d *daemon) list(w http.ResponseWriter, r *http.Request) {
	var filters map[string][]string
	_ = json.Unmarshal([]byte(r.URL.Query().Get("filters")), &filters)
	key, value, _ := strings.Cut(filters["label"][0], "=")
	out := []map[string]string{}
	for _, b := range d.boxes {
		if d.ignoreLabel || b.labels[key] == value {
			out = append(out, map[string]string{"Id": b.name})
		}
	}
	_ = json.NewEncoder(w).Encode(out)
}

func platform(name string, lines ...line) *box {
	return &box{name: name, labels: map[string]string{observe.LabelPlatform: "true"}, lines: lines}
}

func at(sec int, text string) line {
	return line{at: t0.Add(time.Duration(sec) * time.Second), text: text}
}

func errLine(sec int, msg, err string) line {
	b, _ := json.Marshal(map[string]any{"time": t0, "level": "ERROR", "msg": msg, "err": err, "user_text": "private words", "chat": 987650001})
	return at(sec, string(b))
}

func observer(t *testing.T, d *daemon) *observe.Observer {
	t.Helper()
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	cli, err := docker.New(strings.Replace(srv.URL, "http", "tcp", 1))
	if err != nil {
		t.Fatal(err)
	}
	return observe.New(observe.Config{
		Engine: cli, Server: "s1", Auth: auth.New(secret, "monitor"), Secrets: []string{secret},
		Now: func() time.Time { return t0.Add(time.Minute) },
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func request(marks map[string]time.Time) monitorv1.ObserveRequest {
	return monitorv1.ObserveRequest{
		Caller: agentv1.Caller{ServiceID: "monitor", ServiceKey: auth.ComputeServiceKey(secret, "monitor")},
		Logs:   true, Marks: marks,
	}
}

func look(t *testing.T, o *observe.Observer, marks map[string]time.Time) monitorv1.ObserveReply {
	t.Helper()
	r, err := o.Observe(context.Background(), request(marks))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func marksOf(r monitorv1.ObserveReply) map[string]time.Time {
	m := map[string]time.Time{}
	for _, c := range r.Containers {
		m[c.Name] = c.Mark
	}
	return m
}

func shared() *daemon {
	return &daemon{boxes: []*box{
		platform("cb-walletd", errLine(1, "transfer failed", "boom")),
		{name: instance, labels: map[string]string{"platform.managed": "true", "platform.instance": "i1"}},
		{name: "mangaflow-server-reader", labels: map[string]string{}, lines: []line{at(1, "ERROR: other project")}},
		{name: "cb-lookalike", labels: map[string]string{}, lines: []line{at(1, "ERROR: other project")}},
		{name: "inst-4a2f4b552d5a0b522e341798", labels: map[string]string{}, lines: []line{at(1, "ERROR: other project")}},
		platform("sbkit-pg", at(1, "ERROR: other project")),
	}}
}

func TestOnlyThePlatformsContainersAreEverRead(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		d := shared()
		d.ignoreLabel = ignore
		r := look(t, observer(t, d), nil)
		var names []string
		for _, c := range r.Containers {
			names = append(names, c.Name)
		}
		if !slices.Equal(names, []string{"cb-walletd", instance}) {
			t.Fatalf("ignoreLabel=%v: reported %v", ignore, names)
		}
		for _, a := range d.asked {
			if strings.HasSuffix(a, "/logs") && !strings.Contains(a, "cb-walletd") && !strings.Contains(a, instance) {
				t.Errorf("ignoreLabel=%v: read %s", ignore, a)
			}
			if !strings.HasPrefix(a, "GET ") {
				t.Errorf("observation changed something: %s", a)
			}
			// An engine that honours the filter is never even asked about
			// another project's container.
			if !ignore && (strings.Contains(a, "mangaflow") || strings.Contains(a, "lookalike") || strings.Contains(a, "4a2f4b")) {
				t.Errorf("looked at another project: %s", a)
			}
		}
	}
}

func TestALineIsReportedOnceAcrossRestartsOfTheAgent(t *testing.T) {
	b := platform("cb-walletd", errLine(1, "a", "x"), errLine(2, "b", "x"))
	d := &daemon{boxes: []*box{b}}
	first := look(t, observer(t, d), nil)
	if n := len(first.Containers[0].Events); n != 2 {
		t.Fatalf("first look: %d events", n)
	}
	again := look(t, observer(t, d), marksOf(first))
	if n := len(again.Containers[0].Events); n != 0 {
		t.Fatalf("seen twice: %d events", n)
	}
	b.lines = append(b.lines, errLine(3, "c", "x"))
	next := look(t, observer(t, d), marksOf(again))
	if ev := next.Containers[0].Events; len(ev) != 1 || ev[0].Message != "c" {
		t.Fatalf("events %+v", ev)
	}
}

func TestARepeatedErrorIsOneEventWithACount(t *testing.T) {
	b := platform("cb-walletd")
	for i := range 500 {
		b.lines = append(b.lines, at(i/100, `{"level":"ERROR","msg":"db","err":"down"}`))
		b.lines[i].at = t0.Add(time.Duration(i) * time.Millisecond)
	}
	r := look(t, observer(t, &daemon{boxes: []*box{b}}), nil)
	ev := r.Containers[0].Events
	if len(ev) != 1 || ev[0].Count != 500 || r.More {
		t.Fatalf("events %+v more=%v", ev, r.More)
	}
}

func TestAFloodOfDifferentErrorsIsCutAndNothingIsLost(t *testing.T) {
	b := platform("cb-walletd")
	for i := range 100 {
		b.lines = append(b.lines, errLine(0, fmt.Sprintf("kind %c%c", 'a'+i/10, 'a'+i%10), "x"))
		b.lines[i].at = t0.Add(time.Duration(i) * time.Millisecond)
	}
	d := &daemon{boxes: []*box{b}}
	o := observer(t, d)
	seen := map[string]int{}
	var marks map[string]time.Time
	for range 6 {
		r := look(t, o, marks)
		marks = marksOf(r)
		for _, e := range r.Containers[0].Events {
			seen[e.Message] += e.Count
		}
		if len(r.Containers[0].Events) > 30 {
			t.Fatal("over the cap")
		}
		if !r.More {
			break
		}
	}
	if len(seen) != 100 {
		t.Fatalf("%d of 100 distinct errors arrived", len(seen))
	}
	for m, n := range seen {
		if n != 1 {
			t.Fatalf("%q counted %d times", m, n)
		}
	}
}

func TestOnlyErrorsLeaveAndOnlyScrubbed(t *testing.T) {
	walletd := platform("cb-walletd",
		at(1, `{"level":"INFO","msg":"hello private words"}`),
		at(2, `{"level":"WARN","msg":"slow"}`),
		errLine(3, "neighbour leaked", "key is uploader-own-value and "+secret),
		at(4, `2026-12-23 10:00:04 UTC [7] ERROR:  invalid input syntax: "my private note"`),
		at(5, `2026-12-23 10:00:04 UTC [7] DETAIL:  Key (email)=(a@b.co) already exists.`),
	)
	inst := &box{name: instance, labels: map[string]string{"platform.managed": "true"},
		env: []string{"PRODUCT_SETTINGS={\"bot_token\":\"uploader-own-value\"}"}}
	r := look(t, observer(t, &daemon{boxes: []*box{walletd, inst}}), nil)
	body, _ := json.Marshal(r)
	for _, leak := range []string{"private", "uploader-own-value", secret, "987650001", "a@b.co", "hello", "slow", "PRODUCT_SETTINGS"} {
		if strings.Contains(string(body), leak) {
			t.Errorf("%q left the server: %s", leak, body)
		}
	}
	if n := len(r.Containers[0].Events); n != 2 {
		t.Fatalf("%d events", n)
	}
}

func TestACrashCarriesItsStackWithoutArguments(t *testing.T) {
	b := platform("cb-creatord",
		at(1, "panic: runtime error: invalid memory address or nil pointer dereference"),
		at(1, "[signal SIGSEGV: segmentation violation]"),
		at(1, ""),
		at(1, "goroutine 7 [running]:"),
		at(1, "github.com/mrjvadi/creator/internal/saga.(*Runner).step(0xc000123456, {0xc0001, 0x2a})"),
		at(1, "\t/src/creator/internal/saga/runner.go:42 +0x1d"),
		at(2, `{"level":"INFO","msg":"started"}`),
	)
	ev := look(t, observer(t, &daemon{boxes: []*box{b}}), nil).Containers[0].Events
	if len(ev) != 1 || ev[0].Kind != monitorv1.EventPanic {
		t.Fatalf("events %+v", ev)
	}
	want := "goroutine 7 [running]:\ngithub.com/mrjvadi/creator/internal/saga.(*Runner).step\n  saga/runner.go:42\n"
	if ev[0].Stack != want {
		t.Fatalf("stack %q", ev[0].Stack)
	}
}

func TestOnlyTheMonitorMayLook(t *testing.T) {
	o := observer(t, shared())
	for _, id := range []string{"creator", "panel", "bot_1"} {
		req := request(nil)
		req.Caller = agentv1.Caller{ServiceID: id, ServiceKey: auth.ComputeServiceKey(secret, id)}
		if _, err := o.Observe(context.Background(), req); err == nil {
			t.Errorf("%s observed", id)
		}
	}
}

func TestStatesAloneReadNoLog(t *testing.T) {
	d := shared()
	req := request(nil)
	req.Logs = false
	r, err := observer(t, d).Observe(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if r.Containers[0].State != "running" || r.Containers[0].Restarts != 2 {
		t.Fatalf("%+v", r.Containers[0])
	}
	for _, a := range d.asked {
		if strings.HasSuffix(a, "/logs") {
			t.Fatalf("read a log with logs off: %s", a)
		}
	}
}
