package providers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mrjvadi/products/kit/secretbox"

	"github.com/mrjvadi/nilagent/internal/llm"
	"github.com/mrjvadi/nilagent/internal/store"
)

type list []store.Provider

func (l list) Providers(context.Context) ([]store.Provider, error) {
	return append([]store.Provider(nil), l...), nil
}

type fallback struct{ asked int }

func (f *fallback) Complete(context.Context, llm.Request) (llm.Answer, error) {
	f.asked++
	return llm.Answer{Text: "built in"}, nil
}

func fake(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer right" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/images/generations":
			_, _ = io.WriteString(w, `{"data":[{"b64_json":"cGljdHVyZQ=="}]}`)
		case "/audio/speech":
			_, _ = io.WriteString(w, "ogg")
		case "/audio/transcriptions":
			if strings.Contains(string(body), "sound") {
				_, _ = io.WriteString(w, `{"text":"  hello "}`)
			}
		case "/chat/completions":
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"from the panel"}}]}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func set(t *testing.T, key string, kinds ...string) (*Set, list) {
	box, err := secretbox.New(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	base := fake(t)
	var l list
	for i, kind := range kinds {
		sealed, err := box.Seal(key, Place(kind))
		if err != nil {
			t.Fatal(err)
		}
		l = append(l, store.Provider{ID: int64(i + 1), Kind: kind, BaseURL: base, Model: "m", Sealed: sealed, Enabled: true})
	}
	return New(l, box), l
}

func TestEachAdapterSpeaksTheOpenAIShape(t *testing.T) {
	s, _ := set(t, "right", Image, Speech, Transcribe)
	ctx := context.Background()
	if p, err := s.Image(ctx, "cat"); err != nil || string(p) != "picture" {
		t.Errorf("image: %q %v", p, err)
	}
	if a, err := s.Speech(ctx, "hi"); err != nil || string(a) != "ogg" {
		t.Errorf("speech: %q %v", a, err)
	}
	if text, err := s.Transcribe(ctx, "voice.ogg", []byte("sound")); err != nil || text != "hello" {
		t.Errorf("transcribe: %q %v", text, err)
	}
	if s.Has(ctx, Vision) || !s.Has(ctx, Image) {
		t.Error("what is offered")
	}
}

func TestARefusedKeyIsNamedAndNeverShown(t *testing.T) {
	s, l := set(t, "wrong", Image)
	ctx := context.Background()
	_, err := s.Image(ctx, "cat")
	var failed *Error
	if !errors.As(err, &failed) || failed.Class != "auth" || strings.Contains(err.Error(), "wrong") {
		t.Errorf("%v", err)
	}
	if err := s.Test(ctx, l[0]); err == nil {
		t.Error("test passed with a wrong key")
	}
}

func TestChatGoesToThePanelFirstAndFallsBack(t *testing.T) {
	ctx := context.Background()
	built := &fallback{}
	good, _ := set(t, "right", Chat)
	if a, err := (Model{Set: good, Fallback: built}).Complete(ctx, llm.Request{Model: "x", Messages: ping()}); err != nil || a.Text != "from the panel" || built.asked != 0 {
		t.Errorf("%+v %v", a, err)
	}
	bad, _ := set(t, "wrong", Chat)
	if a, err := (Model{Set: bad, Fallback: built}).Complete(ctx, llm.Request{Model: "x", Messages: ping()}); err != nil || a.Text != "built in" {
		t.Errorf("%+v %v", a, err)
	}
}
