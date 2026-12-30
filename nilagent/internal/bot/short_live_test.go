package bot

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/mrjvadi/nilagent/internal/llm"
	"github.com/mrjvadi/nilagent/internal/search"
	"github.com/mrjvadi/nilagent/internal/settings"
)

type shortAsked struct{ First, Again string }

// liveMax is how many HTTP requests a live test may send when
// NILAGENT_LIVE_MAX does not say.
const liveMax = 40

// capped stands in front of the endpoint: it forwards at most max requests,
// retries included, and refuses the rest without sending them.
type capped struct {
	max, sent, refused atomic.Int64
}

func (c *capped) reached() bool { return c.sent.Load() >= c.max.Load() }

func (c *capped) front(t *testing.T, endpoint string) string {
	t.Helper()
	target, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal("NILAGENT_LIVE_LLM is not an address")
	}
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(target) }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c.sent.Add(1) > c.max.Load() {
			c.sent.Add(-1)
			c.refused.Add(1)
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestTheLiveCapCountsEveryRequest(t *testing.T) {
	var got atomic.Int64
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		got.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer endpoint.Close()
	c := &capped{}
	c.max.Store(3)
	model := llm.New(c.front(t, endpoint.URL), "", time.Second)
	model.Pause = time.Millisecond
	for range 4 {
		_, _ = model.Complete(t.Context(), llm.Request{Model: "m"})
	}
	if got.Load() != 3 || c.sent.Load() != 3 || c.refused.Load() == 0 {
		t.Errorf("reached the endpoint %d times, counted %d, refused %d", got.Load(), c.sent.Load(), c.refused.Load())
	}
}

// Fifteen messages, each followed at once by another person's wording of it:
// the length of what is seen and the requests each takes, short answers, shared
// ones and wishes for later. It stops at NILAGENT_LIVE_MAX requests (40).
// Without NILAGENT_LIVE_SEARCH nothing can be searched.
//
//	NILAGENT_LIVE_LLM=... NILAGENT_LIVE_MODEL=... go test ./internal/bot -run 'TestLiveShort$' -v -timeout 1h
func TestLiveShort(t *testing.T) {
	endpoint, name := os.Getenv("NILAGENT_LIVE_LLM"), os.Getenv("NILAGENT_LIVE_MODEL")
	if endpoint == "" {
		t.Skip("set NILAGENT_LIVE_LLM and NILAGENT_LIVE_MODEL")
	}
	raw, err := os.ReadFile("testdata/short.json")
	if err != nil {
		t.Fatal(err)
	}
	var list []shortAsked
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	limit := &capped{}
	limit.max.Store(liveMax)
	if n, err := strconv.ParseInt(os.Getenv("NILAGENT_LIVE_MAX"), 10, 64); err == nil && n >= 0 {
		limit.max.Store(n)
	}
	w := sharing(t)
	w.change(func(s *settings.Settings) {
		s.Model, s.Limits.MaxSteps, s.Features.LearnProfile = name, 3, false
	})
	model := llm.New(limit.front(t, endpoint), os.Getenv("NILAGENT_LIVE_KEY"), 2*time.Minute)
	w.bot.c.Model, w.bot.c.Bank.Model = model, model
	w.bot.c.Tools.Prices = &counted{}
	w.bot.c.Tools.Search = nil
	if at := os.Getenv("NILAGENT_LIVE_SEARCH"); at != "" {
		w.bot.c.Tools.Search = search.New(at)
	}
	gap, _ := time.ParseDuration(os.Getenv("NILAGENT_LIVE_PAUSE"))
	asked, free := 0, 0
	ask := func(who int64, text string) {
		if text == "" || limit.reached() {
			return
		}
		time.Sleep(gap)
		before := limit.sent.Load()
		w.now.Add(90)
		w.tg.reset()
		said := w.heard(who, text) //nolint:contextcheck // updates come as from Telegram
		took := limit.sent.Load() - before
		asked++
		if took == 0 {
			free++
		}
		if strings.Contains(said, ":::") {
			t.Errorf("a mark was sent for %q: %q", text, said)
		}
		t.Logf("%3d visible, %d requests: %q -> %q %s", utf8.RuneCountInString(said), took, text, said, w.buttons())
	}
	for _, c := range list {
		ask(owner, c.First)
		ask(guest, c.Again)
	}
	t.Logf("%d messages, %d without the model; %d requests sent of at most %d, %d refused at the cap", asked, free,
		limit.sent.Load(), limit.max.Load(), limit.refused.Load())
}
