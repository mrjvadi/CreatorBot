package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/mrjvadi/ads/internal/service"
)

// What the member-bot is told decides whether it keeps the event.
func TestAnEventIsConfirmedUnlessItCanStillApply(t *testing.T) {
	for _, c := range []struct {
		name string
		body string
		err  error
		done bool
	}{
		{"stored", `{}`, nil, true},
		{"never valid", `{}`, service.Fault{Code: service.CodeInvalidArgument, Message: "no such link"}, true},
		{"not JSON", `{`, nil, true},
		{"database away", `{}`, errors.New("connection refused"), false},
		{"internal", `{}`, service.Fault{Code: service.CodeInternal}, false},
	} {
		h := confirmed(slog.New(slog.DiscardHandler), func(context.Context, struct{}) error { return c.err })
		rep, err := h(context.Background(), []byte(c.body))
		raw, _ := json.Marshal(rep)
		var got struct {
			Error *struct{} `json:"error"`
		}
		if err != nil || json.Unmarshal(raw, &got) != nil || (got.Error == nil) != c.done {
			t.Errorf("%s: %s %v", c.name, raw, err)
		}
	}
}
