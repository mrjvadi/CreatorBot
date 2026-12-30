package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
)

type fakeReq struct {
	Instance string `json:"instance"`
	Secret   string `json:"secret"`
}

func TestRefusedCommandsAreLoggedWithoutSecrets(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	h := handle("provision", func(_ context.Context, r fakeReq) (struct{}, error) {
		return struct{}{}, errorsv1.New(errorsv1.CodeInvalidArgument, "bad id")
	}, func(r fakeReq) string { return r.Instance }, log)

	if _, err := h(context.Background(), []byte(`{"instance":"inst:pur_1","secret":"hunter2"}`)); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"level=WARN", "command=provision", "instance=inst:pur_1", "code=invalid_argument"} {
		if !strings.Contains(out, want) {
			t.Errorf("log %q lacks %q", out, want)
		}
	}
	if strings.Contains(out, "hunter2") {
		t.Errorf("secret leaked: %q", out)
	}

	buf.Reset()
	hOK := handle("status", func(_ context.Context, r fakeReq) (struct{}, error) {
		return struct{}{}, errorsv1.New(errorsv1.CodeNotFound, "x")
	}, func(r fakeReq) string { return r.Instance }, log)
	_, _ = hOK(context.Background(), []byte(`{"instance":"a"}`))
	if buf.Len() != 0 {
		t.Errorf("non-refusal logged: %q", buf.String())
	}
}
