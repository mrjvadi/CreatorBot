package collector

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mrjvadi/creatorbot/log-collector/internal/store"
	"github.com/mrjvadi/creatorbot/shared/pkg/logger"
	"github.com/mrjvadi/creatorbot/shared/pkg/ports"
)

type fakeColl struct{ inserted []any }

func (f *fakeColl) InsertOne(_ context.Context, doc any) (string, error) {
	f.inserted = append(f.inserted, doc)
	return "1", nil
}
func (f *fakeColl) FindOne(context.Context, any, any) error { return nil }
func (f *fakeColl) Find(context.Context, any, any, ...ports.FindOption) error {
	return nil
}
func (f *fakeColl) UpdateOne(context.Context, any, any) error { return nil }
func (f *fakeColl) DeleteOne(context.Context, any) error      { return nil }
func (f *fakeColl) CountDocuments(context.Context, any) (int64, error) {
	return 0, nil
}
func (f *fakeColl) CreateIndex(context.Context, any, bool) error { return nil }

type fakeStore struct{ coll *fakeColl }

func (f *fakeStore) Collection(string) ports.Collection { return f.coll }
func (f *fakeStore) Ping(context.Context) error         { return nil }
func (f *fakeStore) Close(context.Context) error        { return nil }

type fakeLog struct{}

func (fakeLog) Debug(string, ...ports.Field)     {}
func (fakeLog) Info(string, ...ports.Field)      {}
func (fakeLog) Warn(string, ...ports.Field)      {}
func (fakeLog) Error(string, ...ports.Field)     {}
func (fakeLog) Fatal(string, ...ports.Field)     {}
func (fakeLog) With(...ports.Field) ports.Logger { return fakeLog{} }

func handle(t *testing.T, ev logger.LogEvent) *fakeColl {
	t.Helper()
	coll := &fakeColl{}
	c := New(store.New(&fakeStore{coll}), nil, fakeLog{}, "warn")
	data, _ := json.Marshal(ev)
	c.Handle(data)
	return coll
}

// Negative: unknown/info/debug levels, own service, forged service names
// and oversized payloads are dropped, never stored or alerted.
func TestHandleDropsInvalidAndOwnEvents(t *testing.T) {
	for _, ev := range []logger.LogEvent{
		{Service: "walletd", Level: "info", Message: "x"},
		{Service: "walletd", Level: "debug", Message: "x"},
		{Service: "walletd", Level: "warning", Message: "x"},
		{Service: "walletd", Level: "<b>warn</b>", Message: "x"},
		{Service: "log-collector", Level: "error", Message: "own failure"},
		{Service: "Bad Service!", Level: "error", Message: "x"},
		{Service: "", Level: "error", Message: "x"},
		{Service: strings.Repeat("a", 65), Level: "error", Message: "x"},
	} {
		if coll := handle(t, ev); len(coll.inserted) != 0 {
			t.Fatalf("event %+v was stored", ev)
		}
	}
	coll := &fakeColl{}
	c := New(store.New(&fakeStore{coll}), nil, fakeLog{}, "warn")
	c.Handle([]byte(strings.Repeat("x", 65<<10)))
	c.Handle([]byte("{not json"))
	if len(coll.inserted) != 0 {
		t.Fatal("oversized/malformed payload stored")
	}
}

// Scrubbing: secrets in message and fields never reach storage.
func TestHandleScrubsBeforeStorage(t *testing.T) {
	coll := handle(t, logger.LogEvent{
		Service: "walletd", Level: "ERROR",
		Message: "failed token=abc123 bot 123456789:AAEabcdefghijklmnopqrstuvwxyz0123 card 4111 1111 1111 1111",
		Fields: map[string]any{
			"password": "hunter2", "api_key": "k", "nested": map[string]any{"secret": "s", "ok": "v"},
			"err": "Authorization: Bearer xyz",
		},
		Timestamp: 99999999999, // future: clamped
	})
	if len(coll.inserted) != 1 {
		t.Fatalf("inserted %d", len(coll.inserted))
	}
	entry := coll.inserted[0].(*store.LogEntry)
	blob, _ := json.Marshal(entry)
	for _, leak := range []string{"abc123", "AAEabcdefghijklmnopqrstuvwxyz", "4111", "hunter2", "Bearer xyz", `"s"`} {
		if strings.Contains(string(blob), leak) {
			t.Fatalf("leak %q in %s", leak, blob)
		}
	}
	if entry.Level != "error" {
		t.Fatalf("level %q", entry.Level)
	}
}

func TestLevelAndMinLevel(t *testing.T) {
	if levelRank("info") != 0 || levelRank("warn") != 1 || levelRank("fatal") != 3 {
		t.Fatal("levelRank wrong")
	}
	if parseMinLevel("off") != 99 || parseMinLevel("bogus") != 1 || parseMinLevel("error") != 2 {
		t.Fatal("parseMinLevel wrong")
	}
	if escapeHTML(`<a href="x">&`) != `&lt;a href="x"&gt;&amp;` {
		t.Fatal("escapeHTML wrong")
	}
	if got := truncateRunes(strings.Repeat("я", 5000), 4000); len([]rune(got)) > 4015 {
		t.Fatal("truncateRunes over cap")
	}
}
