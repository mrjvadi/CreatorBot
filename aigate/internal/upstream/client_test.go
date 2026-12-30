package upstream_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"

	"github.com/mrjvadi/aigate/internal/upstream"
)

const good = `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"hi"}}],
"usage":{"prompt_tokens":3,"completion_tokens":2,"cost":0.000123}}`

func serve(t *testing.T, h http.HandlerFunc) (string, *atomic.Int64) {
	t.Helper()
	n := &atomic.Int64{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		h(w, r)
	}))
	t.Cleanup(s.Close)
	return s.URL, n
}

func client(attempt time.Duration, urls ...string) *upstream.Client {
	var eps []upstream.Endpoint
	for i, u := range urls {
		eps = append(eps, upstream.Endpoint{Name: fmt.Sprint("u", i), Kind: upstream.KindOpenRouter, BaseURL: u, APIKey: "sk-secret"})
	}
	return upstream.NewClient(eps, attempt, time.Now)
}

func call(targets ...string) upstream.Call {
	c := upstream.Call{Messages: []aiv1.Message{{Role: "user", Content: "q"}}, MaxOutput: 20,
		MaxInNanoUSDPerMTok: 1_500_000_000, MaxOutNanoUSDPerMTok: 2_000_000_000}
	for _, t := range targets {
		c.Targets = append(c.Targets, upstream.Target{Upstream: t, Model: "m"})
	}
	return c
}

func TestTheRequestCapsTokensAndPriceAndTheCostIsReadAsText(t *testing.T) {
	var body map[string]any
	var auth, path string
	url, _ := serve(t, func(w http.ResponseWriter, r *http.Request) {
		auth, path = r.Header.Get("Authorization"), r.URL.Path
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		_, _ = io.WriteString(w, good)
	})
	a, err := client(time.Second, url).Complete(context.Background(), call("u0"))
	if err != nil || a.Text != "hi" || a.CostUSD != "0.000123" || a.InputTokens != 3 || !a.HasUsage {
		t.Fatalf("%+v %v", a, err)
	}
	price := body["provider"].(map[string]any)["max_price"].(map[string]any)
	if auth != "Bearer sk-secret" || path != "/chat/completions" || body["max_completion_tokens"].(float64) != 20 ||
		price["prompt"].(float64) != 1.5 || price["completion"].(float64) != 2 {
		t.Fatalf("%s %s %v", auth, path, body)
	}
}

func TestOnlyARefusalBeforeGenerationIsRetriedAndOnlyOnce(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		calls  int64
		class  upstream.Class
	}{
		"busy":        {429, 2, upstream.NotBilled},
		"unavailable": {503, 2, upstream.NotBilled},
		"bad request": {400, 1, upstream.NotBilled},
		"no credit":   {402, 1, upstream.NotBilled},
		"timeout":     {408, 1, upstream.Unknown},
		"server":      {500, 1, upstream.Unknown},
	} {
		url, n := serve(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, `{"error":{"message":"secret upstream text"}}`)
		})
		_, err := client(time.Second, url).Complete(context.Background(), call("u0"))
		var e *upstream.Error
		if !errors.As(err, &e) || e.Class != c.class || n.Load() != c.calls {
			t.Errorf("%s: %v after %d calls", name, err, n.Load())
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: upstream text in the error", name)
		}
	}
}

func TestTheSecondUpstreamIsTriedWhenTheFirstRefuses(t *testing.T) {
	bad, _ := serve(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) })
	ok, n := serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, good) })
	a, err := client(time.Second, bad, ok).Complete(context.Background(), call("u0", "u1"))
	if err != nil || a.Target.Upstream != "u1" || n.Load() != 1 {
		t.Fatalf("%+v %v", a, err)
	}
	a, err = client(time.Second, "http://127.0.0.1:1", ok).Complete(context.Background(), call("u0", "u1"))
	if err != nil || a.Target.Upstream != "u1" {
		t.Fatalf("a refused connection: %+v %v", a, err)
	}
}

func TestATimeoutOrACutBodyIsUnknownAndNotRetried(t *testing.T) {
	release := make(chan struct{})
	slow, n := serve(t, func(http.ResponseWriter, *http.Request) { <-release })
	defer close(release)
	_, err := client(50*time.Millisecond, slow).Complete(context.Background(), call("u0"))
	var e *upstream.Error
	if !errors.As(err, &e) || e.Class != upstream.Unknown || n.Load() != 1 {
		t.Fatalf("timeout: %v %d", err, n.Load())
	}
	cut, n2 := serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, good[:40]) })
	_, err = client(time.Second, cut).Complete(context.Background(), call("u0"))
	if !errors.As(err, &e) || e.Class != upstream.Unknown || n2.Load() != 1 {
		t.Fatalf("cut: %v %d", err, n2.Load())
	}
}

func TestAMidAnswerErrorKeepsTheTextAndUsage(t *testing.T) {
	url, _ := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","error":{"code":502},"message":{"content":"hal"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	})
	a, err := client(time.Second, url).Complete(context.Background(), call("u0"))
	if err != nil || a.FinishReason != "error" || a.Text != "hal" || a.CostUSD != "" {
		t.Fatalf("%+v %v", a, err)
	}
}

func TestAProviderThatKeepsFailingIsLeftAloneForAWhile(t *testing.T) {
	url, n := serve(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) })
	c := client(time.Second, url)
	for range 10 {
		_, _ = c.Complete(context.Background(), call("u0"))
	}
	if n.Load() != 5 {
		t.Fatalf("%d calls reached a broken provider", n.Load())
	}
}
