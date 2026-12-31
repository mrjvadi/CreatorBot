package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/mrjvadi/creatorbot/log-collector/internal/store"
	"github.com/mrjvadi/creatorbot/shared/pkg/ports"
)

type fakeColl struct{}

func (fakeColl) InsertOne(context.Context, any) (string, error) { return "", nil }
func (fakeColl) FindOne(context.Context, any, any) error        { return nil }
func (fakeColl) Find(context.Context, any, any, ...ports.FindOption) error {
	return errors.New("mongo secret internals")
}
func (fakeColl) UpdateOne(context.Context, any, any) error { return nil }
func (fakeColl) DeleteOne(context.Context, any) error      { return nil }
func (fakeColl) CountDocuments(context.Context, any) (int64, error) {
	return 0, nil
}
func (fakeColl) CreateIndex(context.Context, any, bool) error { return nil }

type fakeStore struct{ pingErr error }

func (f fakeStore) Collection(string) ports.Collection { return fakeColl{} }
func (f fakeStore) Ping(context.Context) error         { return f.pingErr }
func (f fakeStore) Close(context.Context) error        { return nil }

func engine(key string, pingErr error) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	New(store.New(fakeStore{pingErr}), key).Register(r)
	return r
}

func get(r *gin.Engine, path, key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if key != "" {
		req.Header.Set("X-API-Key", key)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// Negative: wrong/empty key, invalid params are 400 (never silently
// ignored), internal errors never leak, health is real readiness.
func TestLogsAuthValidationAndHealth(t *testing.T) {
	r := engine("s3cret-key", nil)
	if w := get(r, "/logs", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("no key: %d", w.Code)
	}
	if w := get(r, "/logs", "wrong"); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key: %d", w.Code)
	}
	for _, path := range []string{
		"/logs?limit=abc", "/logs?limit=0", "/logs?limit=501", "/logs?skip=-1",
		"/logs?skip=10001", "/logs?level=info", "/logs?from=nope",
		"/logs?from=2026-01-02T00:00:00Z&to=2026-01-01T00:00:00Z",
	} {
		if w := get(r, path, "s3cret-key"); w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	// Valid query reaches the store; its error text stays inside.
	w := get(r, "/logs?level=error&limit=10", "s3cret-key")
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "mongo secret") {
		t.Fatalf("error leak: %d %s", w.Code, w.Body)
	}
	if w := get(r, "/health", ""); w.Code != http.StatusOK {
		t.Fatalf("health ok: %d", w.Code)
	}
	down := engine("k", errors.New("down"))
	if w := get(down, "/health", ""); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("health must fail when store is down: %d", w.Code)
	}
	// Fail-closed: no configured key rejects everyone.
	if w := get(engine("", nil), "/logs", "anything"); w.Code != http.StatusUnauthorized {
		t.Fatalf("empty configured key must fail closed: %d", w.Code)
	}
}
