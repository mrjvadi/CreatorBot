package llm

import (
	"context"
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
)

func server(t *testing.T, statuses ...int) (*Client, *atomic.Int32) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			t.Error("no key")
		}
		i := int(n.Add(1)) - 1
		if i < len(statuses) && statuses[i] != 200 {
			http.Error(w, "provider says sk-test leaked", statuses[i])
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"","tool_calls":[{"type":"function","function":{"name":"f","arguments":"{}"}}]}}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`)
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "sk-test", time.Second)
	c.Pause = time.Millisecond
	return c, &n
}

var ask = Request{Model: "m", Messages: []aiv1.Message{{Role: "user", Content: "secret question"}}}

func TestABusyProviderIsAskedOnceMoreAndNoMoreThanThat(t *testing.T) {
	for _, tc := range []struct {
		statuses []int
		calls    int32
		ok       bool
	}{
		{[]int{429, 200}, 1, false}, {[]int{503, 503, 200}, 2, false}, {[]int{400, 200}, 1, false}, {[]int{401}, 1, false},
	} {
		c, n := server(t, tc.statuses...)
		a, err := c.Complete(context.Background(), ask)
		if n.Load() != tc.calls || (err == nil) != tc.ok {
			t.Errorf("%v: calls=%d err=%v", tc.statuses, n.Load(), err)
		}
		if tc.ok && (a.Tokens != 12 || len(a.ToolCalls) != 1 || a.ToolCalls[0].ID != "call_0") {
			t.Error(a)
		}
		if err != nil && (strings.Contains(err.Error(), "sk-test") || strings.Contains(err.Error(), "secret")) {
			t.Error("error leaks:", err)
		}
	}
}

func TestACancelledRunIsNotAProviderFailure(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-block }))
	defer func() { close(block); srv.Close() }()
	c := New(srv.URL, "sk-test", time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Complete(ctx, ask); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	if s := fmt.Sprintf("%v %+v %#v", c, c, c); strings.Contains(s, "sk-test") {
		t.Error("printing the client shows the key")
	}
}

func TestTheBoundsOfAnAnswerAreDroppedForAnEndpointThatRefusesThem(t *testing.T) {
	var bounded, plain atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"reasoning_effort":"low"`) {
			bounded.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"unknown field reasoning_effort"}}`)
			return
		}
		plain.Add(1)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()
	c := New(srv.URL, "", time.Second)
	for range 3 {
		if a, err := c.Complete(context.Background(), Request{Model: "m"}); err != nil || a.Text != "ok" {
			t.Fatal(a, err)
		}
	}
	if bounded.Load() != 1 || plain.Load() != 3 {
		t.Errorf("%d bounded, %d plain", bounded.Load(), plain.Load())
	}
}
