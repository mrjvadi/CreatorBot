package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	servicev1 "github.com/mrjvadi/platform-contracts/service/v1"
)

type conn bool

func (c conn) IsConnected() bool { return bool(c) }

func probe(t *testing.T, nats conn, dbErr error, path string) int {
	t.Helper()
	h := newHealth(servicev1.Identity{Name: "groupwatch", Version: "t", Instance: "i"}, nats, func() error { return dbErr })
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code
}

func TestHealthLiveAlwaysReadyNeedsNatsAndPostgres(t *testing.T) {
	if c := probe(t, false, errors.New("down"), "/healthz"); c != 200 {
		t.Errorf("healthz = %d", c)
	}
	if c := probe(t, true, nil, "/readyz"); c != 200 {
		t.Errorf("readyz = %d", c)
	}
	if c := probe(t, false, nil, "/readyz"); c != 503 {
		t.Errorf("readyz without nats = %d", c)
	}
	if c := probe(t, true, errors.New("down"), "/readyz"); c != 503 {
		t.Errorf("readyz without postgres = %d", c)
	}
}
