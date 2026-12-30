package tg

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func noWait(context.Context, time.Duration) bool { return true }

func TestPollDeliversEachUpdateAndMovesTheOffsetPastThem(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	var offsets []int64
	api := &fakeAPI{t: t, handler: func(_ string, p map[string]any) (int, string) {
		offsets = append(offsets, int64(p["offset"].(float64)))
		if calls++; calls > 1 {
			cancel()
			return ok(`[]`)
		}
		return ok(`[{"update_id":40},{"update_id":41}]`)
	}}
	srv, c := api.serve()
	defer srv.Close()
	var seen []int64
	err := Poll(ctx, PollConfig{Source: c, Allowed: []string{UpdateMessage}, Wait: noWait,
		Handle: func(_ context.Context, u Update) error { seen = append(seen, u.UpdateID); return nil }})
	if err != nil || len(seen) != 2 || offsets[1] != 42 {
		t.Errorf("err=%v seen=%v offsets=%v", err, seen, offsets)
	}
}

func TestPollStopsOnARejectedTokenAndKeepsGoingOnOtherFailures(t *testing.T) {
	n := 0
	api := &fakeAPI{t: t, handler: func(string, map[string]any) (int, string) {
		if n++; n == 1 {
			return 502, `{"ok":false,"error_code":502,"description":"bad gateway"}`
		}
		return 401, `{"ok":false,"error_code":401,"description":"Unauthorized"}`
	}}
	srv, c := api.serve()
	defer srv.Close()
	var errs []error
	err := Poll(context.Background(), PollConfig{Source: c, Wait: noWait,
		Handle:  func(context.Context, Update) error { return nil },
		OnError: func(e error) { errs = append(errs, e) }})
	if !errors.Is(err, ErrTokenRejected) || n != 2 || len(errs) != 2 {
		t.Errorf("err=%v calls=%d errs=%v", err, n, errs)
	}
	for _, e := range errs {
		if strings.Contains(e.Error(), "super-secret") {
			t.Errorf("token in error: %v", e)
		}
	}
}

func TestPollWaitsOutARateLimitAndDropsAFailingUpdate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	api := &fakeAPI{t: t, handler: func(string, map[string]any) (int, string) {
		switch n++; n {
		case 1:
			return 429, `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":7}}`
		case 2:
			return ok(`[{"update_id":1}]`)
		}
		cancel()
		return ok(`[]`)
	}}
	srv, c := api.serve()
	defer srv.Close()
	var waits []time.Duration
	var failed []error
	err := Poll(ctx, PollConfig{Source: c,
		Wait:    func(_ context.Context, d time.Duration) bool { waits = append(waits, d); return true },
		Handle:  func(context.Context, Update) error { return errors.New("boom") },
		OnError: func(e error) { failed = append(failed, e) }})
	if err != nil || len(waits) != 1 || waits[0] != 7*time.Second || len(failed) != 2 {
		t.Errorf("err=%v waits=%v failed=%v", err, waits, failed)
	}
}

func TestMessageDecodesRepliesForwardsAndJoins(t *testing.T) {
	var u Update
	body := `{"update_id":1,"message":{"message_id":1,"date":99,"chat":{"id":-1,"type":"supergroup"},
	  "from":{"id":9},"reply_to_message":{"message_id":0,"from":{"id":4}},"forward_origin":{"type":"channel"},
	  "new_chat_members":[{"id":5,"first_name":"x"}],"left_chat_member":{"id":6}}}`
	if err := json.Unmarshal([]byte(body), &u); err != nil {
		t.Fatal(err)
	}
	m := u.Message
	if m.Date != 99 || m.ReplyToMessage.From.ID != 4 || m.ForwardOrigin.Type != "channel" ||
		m.NewChatMembers[0].ID != 5 || m.LeftChatMember.ID != 6 {
		t.Errorf("message = %+v", m)
	}
}
