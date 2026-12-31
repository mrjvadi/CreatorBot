package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/edge/internal/lookup"
)

// cached is the lookup edged runs with, against the test broker.
func cached(t *testing.T, url string) lookup.Lookup {
	t.Helper()
	conn, err := natsx.Connect(url, "t", quiet(), natsx.WithIdentity(testKeys["edge"], testRegistry()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(conn.Close)
	return lookup.NewCached(&lookup.NATS{Conn: conn, ServiceID: "edge"}, lookup.TTLs{})
}

func send(t *testing.T, addr, method, path, host, body string, hdr map[string]string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, "http://"+addr+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestAskSaysYesOnlyOnCreatorsYes(t *testing.T) {
	url := broker(t)
	fc := standard("http://127.0.0.1:1")
	fc.allow = func(h string) (bool, bool) {
		switch h {
		case "app.example.com", "slug.bots.test":
			return true, false
		case "err.example.com":
			return false, true
		}
		return false, false
	}
	fc.serve(t, url)
	ask := httptest.NewServer(controlHandler(func() string { return "bots.test" }, quiet(), cached(t, url), http.NotFoundHandler()))
	defer ask.Close()
	addr := strings.TrimPrefix(ask.URL, "http://")

	for domain, want := range map[string]int{
		"app.example.com": 200, "APP.Example.com.": 200, "slug.bots.test": 200,
		"evil.example.com": 403, "unknown.bots.test": 403, "err.example.com": 503,
		"a.b.bots.test": 403, "bots.test": 403, "10.0.0.1": 403, "*.example.com": 403, "": 403,
	} {
		if got, _ := send(t, addr, "GET", "/ask?domain="+domain, "edged", "", nil); got != want {
			t.Errorf("%q: %d, want %d", domain, got, want)
		}
	}
	before := fc.allowCalls.Load()
	send(t, addr, "GET", "/ask?domain=x.y.bots.test", "edged", "", nil)
	send(t, addr, "GET", "/ask?domain=app.example.com", "edged", "", nil)
	if fc.allowCalls.Load() != before {
		t.Error("an impossible name or a cached answer reached creator")
	}
}

type slowLookup struct{ err error }

func (s slowLookup) Allow(ctx context.Context, _ string) (bool, error) {
	if s.err != nil {
		return true, s.err
	}
	<-ctx.Done()
	return false, ctx.Err()
}

func (slowLookup) Route(context.Context, string) (creatorv1.EdgeRoute, error) {
	return creatorv1.EdgeRoute{}, nil
}

func TestAskIsNotAYesWhenCreatorIsSlowOrFails(t *testing.T) {
	for name, lk := range map[string]slowLookup{"timeout": {}, "error": {err: errors.New("down")}} {
		h := askHandler{lookup: lk, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/ask?domain=a.example.com", nil).WithContext(ctx))
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
}
