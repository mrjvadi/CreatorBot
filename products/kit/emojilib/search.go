package emojilib

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nats-io/nats.go"

	emojiv1 "github.com/mrjvadi/platform-contracts/emoji/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
)

// Why a search gave nothing.
var (
	ErrSearchOff = errors.New("emojilib: search is not available")
	ErrLimited   = errors.New("emojilib: too many searches")
)

// Searcher searches Telegram's own emoji.
type Searcher interface {
	Search(ctx context.Context, kind, query string) (emojiv1.SearchReply, error)
}

// Bus is the signed bus connection a search needs; *natsx.Conn is one.
// The request is signed with this instance's own key and the reply is
// verified against the registry (LAW-SECCLOSE-01).
type Bus interface {
	RequestRaw(ctx context.Context, subject string, data []byte) ([]byte, error)
}

// Platform is the Searcher that asks the platform over the bus.
type Platform struct {
	Bus      Bus
	Instance string
}

const searchTimeout = 15 * time.Second

// Search implements Searcher. Nobody answering is the same as search being off.
func (p Platform) Search(ctx context.Context, kind, query string) (emojiv1.SearchReply, error) {
	var zero emojiv1.SearchReply
	body, err := json.Marshal(emojiv1.SearchRequest{Instance: p.Instance, Kind: kind, Query: query})
	if err != nil {
		return zero, err
	}
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	data, err := p.Bus.RequestRaw(ctx, emojiv1.SubjSearch, body)
	if errors.Is(err, nats.ErrNoResponders) {
		return zero, ErrSearchOff
	}
	if err != nil {
		return zero, fmt.Errorf("emojilib: asking the platform: %w", err)
	}
	var reply errorsv1.Reply[emojiv1.SearchReply]
	if err := json.Unmarshal(data, &reply); err != nil {
		return zero, fmt.Errorf("emojilib: reading the answer: %w", err)
	}
	if reply.Error != nil {
		switch errorsv1.Reason(reply.Error) {
		case emojiv1.ReasonOff:
			return zero, ErrSearchOff
		case emojiv1.ReasonLimited:
			return zero, ErrLimited
		}
		return zero, fmt.Errorf("emojilib: the platform refused: %s", reply.Error.Code)
	}
	if reply.Result == nil {
		return zero, errors.New("emojilib: an empty answer")
	}
	return *reply.Result, nil
}

// kindOf reads what a person typed: nothing asks for the featured sets, one
// emoji for custom emoji like it, words for sets.
func kindOf(q string) (kind, query string) {
	q = strings.TrimSpace(q)
	switch {
	case q == "":
		return emojiv1.KindFeatured, ""
	case ValidAlt(q):
		return emojiv1.KindEmoji, q
	}
	return emojiv1.KindSets, q
}
