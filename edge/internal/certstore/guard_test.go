package certstore

import (
	"bytes"
	"context"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
)

func TestChangesAreLoggedAndTheOldValueKept(t *testing.T) {
	var logged bytes.Buffer
	history := t.TempDir()
	s := NewServer(&certmagic.FileStorage{Path: t.TempDir()}, history, slog.New(slog.NewTextHandler(&logged, nil)))
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return day }
	web := httptest.NewServer(s.For("e3"))
	defer web.Close()
	c := NewClient(web.URL, web.Client())
	ctx := context.Background()
	const key = "certificates/ca/a.example.com/a.example.com.key"
	old := filepath.Join(history, filepath.FromSlash(key))

	for _, v := range []string{"good", "good", "bad", "worse"} {
		if err := c.Store(ctx, key, []byte(v)); err != nil {
			t.Fatal(err)
		}
	}
	if v, err := os.ReadFile(old + "~20261201"); err != nil || string(v) != "good" {
		t.Fatalf("kept %q %v", v, err)
	}
	if got := logged.String(); strings.Count(got, "change=overwrite") != 2 || !strings.Contains(got, "edge=e3") ||
		!strings.Contains(got, "key="+key) || strings.Contains(got, "worse") {
		t.Fatalf("log: %s", got)
	}
	// Deleting a directory keeps everything that was under it.
	day = day.Add(24 * time.Hour)
	if err := c.Delete(ctx, "certificates"); err != nil || c.Exists(ctx, key) {
		t.Fatalf("delete: %v", err)
	}
	if v, err := os.ReadFile(old + "~20261202"); err != nil || string(v) != "worse" {
		t.Fatalf("kept after delete %q %v", v, err)
	}
	if !strings.Contains(logged.String(), "change=delete") {
		t.Fatal("the delete is not logged")
	}
	// Only so many days are kept.
	for i := range keptVersions + 3 {
		day = day.Add(24 * time.Hour)
		for _, v := range []string{"a" + string(rune('a'+i)), "b"} {
			if err := c.Store(ctx, key, []byte(v)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if left, _ := filepath.Glob(old + "~*"); len(left) != keptVersions {
		t.Fatalf("%d versions", len(left))
	}
}

func TestTheStorageCannotGrowWithoutEnd(t *testing.T) {
	s, a, _ := two(t)
	s.maxKeys, s.maxBytes = 2, 10
	ctx := context.Background()
	if err := a.Store(ctx, "a", []byte("1234")); err != nil {
		t.Fatal(err)
	}
	if err := a.Store(ctx, "b", []byte("12345678")); err == nil {
		t.Fatal("past the size")
	}
	if err := a.Store(ctx, "b", []byte("12")); err != nil {
		t.Fatal(err)
	}
	if err := a.Store(ctx, "c", []byte("1")); err == nil {
		t.Fatal("past the number of keys")
	}
	if err := a.Delete(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if err := a.Store(ctx, "c", []byte("1")); err != nil {
		t.Fatalf("room freed: %v", err)
	}
	// With no room to keep the old value, it is not overwritten.
	s.maxHistory = 0
	if err := a.Store(ctx, "c", []byte("2")); err == nil {
		t.Fatal("overwritten without keeping")
	}
}
