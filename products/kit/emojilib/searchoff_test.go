package emojilib_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/nats-io/nats.go"

	emojiv1 "github.com/mrjvadi/platform-contracts/emoji/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/products/kit/emojilib"
)

type busAnswer struct {
	body string
	err  error
}

func (b busAnswer) RequestWithContext(context.Context, string, []byte) (*nats.Msg, error) {
	if b.err != nil {
		return nil, b.err
	}
	return &nats.Msg{Data: []byte(b.body)}, nil
}

// Before the platform runs the search, and before its owner allows it on an
// account, the answer is the same: off.
func TestNoSearchServiceAndNoGrantAreBothOff(t *testing.T) {
	refusal, err := json.Marshal(errorsv1.Fail[emojiv1.SearchReply](
		errorsv1.New(errorsv1.CodeFailedPrecondition, "search is off").WithReason(emojiv1.ReasonOff)))
	if err != nil {
		t.Fatal(err)
	}
	for name, bus := range map[string]busAnswer{
		"nobody listens": {err: nats.ErrNoResponders},
		"no account yet": {body: string(refusal)},
	} {
		_, err := emojilib.Platform{Bus: bus, Instance: "i1"}.Search(context.Background(), emojiv1.KindFeatured, "")
		if !errors.Is(err, emojilib.ErrSearchOff) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSavedEmojiAndSetLinksWorkWhileSearchIsOff(t *testing.T) {
	r := newRig(t)
	r.search.err = emojilib.ErrSearchOff
	r.want(t, "GET", "/api/emoji/search", "", 409, "search_off")
	r.want(t, "GET", "/api/emoji/search?q=cat", "", 409, "search_off")
	r.want(t, "POST", "/api/emoji/sets", `{"link":"t.me/addemoji/Hot"}`, 200, `"added":2`)
	r.want(t, "POST", "/api/emoji/keep", `{"id":"12"}`, 200)
	r.want(t, "GET", "/api/emoji", "", 200, `"id":"11"`, `"id":"12"`, `"on":true`)
	if w := r.call("GET", "/api/emoji/file/11", ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
}
