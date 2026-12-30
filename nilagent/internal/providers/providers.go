// Package providers talks to the model services the operator set up in the
// panel, each OpenAI-compatible. Their keys are sealed at rest and no error
// carries one.
package providers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mrjvadi/products/kit/secretbox"

	"github.com/mrjvadi/nilagent/internal/llm"
	"github.com/mrjvadi/nilagent/internal/store"
)

// The kinds of service.
const (
	Chat       = "chat"
	Image      = "image"
	Speech     = "speech"
	Transcribe = "transcribe"
	Vision     = "vision"
)

// Kinds are all of them.
func Kinds() []string { return []string{Chat, Image, Speech, Transcribe, Vision} }

const (
	timeout = 2 * time.Minute
	// maxAnswer bounds a picture or an audio file.
	maxAnswer = 12 << 20
)

// Error is a failed call; Class is "auth", "busy", "server", "timeout",
// "network", "garbled" or "none".
type Error struct{ Class string }

func (e *Error) Error() string { return "providers: " + e.Class }

// Store is where the providers are kept.
type Store interface {
	Providers(ctx context.Context) ([]store.Provider, error)
}

// Set is the providers as they are set up now.
type Set struct {
	// gates hold back the providers whose limit is reached.
	gates sync.Map
	Store Store
	Box   *secretbox.Box
	HTTP  *http.Client
}

// New builds a Set.
func New(st Store, box *secretbox.Box) *Set {
	return &Set{Store: st, Box: box, HTTP: &http.Client{Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Place binds a sealed key to its kind, so a row copied elsewhere does not open.
func Place(kind string) string { return "nilagent:provider:" + kind }

func (s *Set) key(p store.Provider) (string, error) {
	if len(p.Sealed) == 0 {
		return "", nil
	}
	k, err := s.Box.Open(p.Sealed, Place(p.Kind))
	if err != nil {
		return "", &Error{Class: "auth"}
	}
	return k, nil
}

// usable are the enabled providers of a kind, the first to try first.
func (s *Set) usable(ctx context.Context, kind string) []store.Provider {
	all, err := s.Store.Providers(ctx)
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(all, func(p store.Provider) bool { return !p.Enabled || p.Kind != kind })
}

// Has reports whether a kind can be offered.
func (s *Set) Has(ctx context.Context, kind string) bool { return len(s.usable(ctx, kind)) > 0 }

// first tries the providers of a kind in turn.
func (s *Set) first(ctx context.Context, kind string, try func(p store.Provider, key string) ([]byte, error)) ([]byte, error) {
	var last error = &Error{Class: "none"}
	for _, p := range s.usable(ctx, kind) {
		key, err := s.key(p)
		if err == nil {
			var out []byte
			if out, err = try(p, key); err == nil {
				return out, nil
			}
		}
		last = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, last
}

func class(status int) string {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return "auth"
	case status == http.StatusTooManyRequests:
		return "busy"
	}
	return "server"
}

func (s *Set) send(ctx context.Context, method, address, key, contentType string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return nil, &Error{Class: "network"}
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := s.HTTP.Do(req)
	if err != nil {
		var t interface{ Timeout() bool }
		if errors.As(err, &t) && t.Timeout() {
			return nil, &Error{Class: "timeout"}
		}
		return nil, &Error{Class: "network"}
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, &Error{Class: class(res.StatusCode)}
	}
	out, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	if err != nil || len(out) > maxAnswer {
		return nil, &Error{Class: "garbled"}
	}
	return out, nil
}

func endpoint(p store.Provider, path string) string { return strings.TrimRight(p.BaseURL, "/") + path }

// Image draws one picture.
func (s *Set) Image(ctx context.Context, prompt string) ([]byte, error) {
	return s.first(ctx, Image, func(p store.Provider, key string) ([]byte, error) {
		body, err := json.Marshal(map[string]any{"model": p.Model, "prompt": prompt, "n": 1, "response_format": "b64_json"})
		if err != nil {
			return nil, &Error{Class: "garbled"}
		}
		raw, err := s.send(ctx, http.MethodPost, endpoint(p, "/images/generations"), key, "application/json", body)
		if err != nil {
			return nil, err
		}
		var out struct {
			Data []struct {
				B64 string `json:"b64_json"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &out) != nil || len(out.Data) == 0 {
			return nil, &Error{Class: "garbled"}
		}
		picture, err := base64.StdEncoding.DecodeString(out.Data[0].B64)
		if err != nil || len(picture) == 0 {
			return nil, &Error{Class: "garbled"}
		}
		return picture, nil
	})
}

// Speech says a text, as Ogg Opus, which Telegram plays as a voice message.
func (s *Set) Speech(ctx context.Context, text string) ([]byte, error) {
	return s.first(ctx, Speech, func(p store.Provider, key string) ([]byte, error) {
		body, err := json.Marshal(map[string]any{"model": p.Model, "input": text, "voice": "alloy", "response_format": "opus"})
		if err != nil {
			return nil, &Error{Class: "garbled"}
		}
		return s.send(ctx, http.MethodPost, endpoint(p, "/audio/speech"), key, "application/json", body)
	})
}

// Transcribe writes down what an audio file says.
func (s *Set) Transcribe(ctx context.Context, name string, audio []byte) (string, error) {
	out, err := s.first(ctx, Transcribe, func(p store.Provider, key string) ([]byte, error) {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		err := w.WriteField("model", p.Model)
		if err == nil {
			var part io.Writer
			if part, err = w.CreateFormFile("file", name); err == nil {
				_, err = part.Write(audio)
			}
		}
		if err == nil {
			err = w.Close()
		}
		if err != nil {
			return nil, &Error{Class: "garbled"}
		}
		raw, err := s.send(ctx, http.MethodPost, endpoint(p, "/audio/transcriptions"), key, w.FormDataContentType(), body.Bytes())
		if err != nil {
			return nil, err
		}
		var got struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &got) != nil || strings.TrimSpace(got.Text) == "" {
			return nil, &Error{Class: "garbled"}
		}
		return []byte(strings.TrimSpace(got.Text)), nil
	})
	return string(out), err
}

// Test asks a provider whether it answers and accepts its key: a chat one by a
// very short completion, any other by listing its models.
func (s *Set) Test(ctx context.Context, p store.Provider) error {
	key, err := s.key(p)
	if err != nil {
		return err
	}
	if p.Kind != Chat {
		_, err := s.send(ctx, http.MethodGet, endpoint(p, "/models"), key, "", nil)
		return err
	}
	_, err = llm.New(p.BaseURL, key, llm.DefaultAttempt).Complete(ctx, llm.Request{Model: p.Model, Messages: ping()})
	var failed *llm.Error
	if errors.As(err, &failed) {
		if failed.Status == http.StatusUnauthorized || failed.Status == http.StatusForbidden {
			return &Error{Class: "auth"}
		}
		return &Error{Class: failed.Class}
	}
	return err
}
