package broadcast

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// fakeQueue is a Queue over a slice of people, one broadcast.
type fakeQueue struct {
	state  map[int64]State
	order  []int64
	status Status
	reason string
	waited *time.Time
}

func newQueue(users ...int64) *fakeQueue {
	q := &fakeQueue{state: map[int64]State{}, order: users, status: Running}
	for _, u := range users {
		q.state[u] = Pending
	}
	return q
}

func (q *fakeQueue) Running(context.Context) (Broadcast, bool, error) {
	return Broadcast{ID: 1, Message: Message{Text: "x"}}, q.status == Running, nil
}

func (q *fakeQueue) Recover(context.Context, int64) (int, error) {
	n := 0
	for u, s := range q.state {
		if s == Sending {
			q.state[u], n = Unknown, n+1
		}
	}
	return n, nil
}

func (q *fakeQueue) Claim(context.Context, int64) (int64, bool, error) {
	if q.status != Running {
		return 0, false, nil
	}
	for _, u := range q.order {
		if q.state[u] == Pending {
			q.state[u] = Sending
			return u, true, nil
		}
	}
	return 0, false, nil
}

func (q *fakeQueue) Settle(_ context.Context, _, u int64, s State) error { q.state[u] = s; return nil }
func (q *fakeQueue) Release(_ context.Context, _, u int64, t time.Time) error {
	q.state[u], q.waited = Pending, &t
	return nil
}

func (q *fakeQueue) Finish(context.Context, int64) error {
	if q.status == Running {
		q.status = Done
	}
	return nil
}

func (q *fakeQueue) Halt(_ context.Context, _ int64, why string) error {
	q.status, q.reason = Paused, why
	return nil
}

func (q *fakeQueue) Fail(_ context.Context, _ int64, why string) error {
	q.status, q.reason = Paused, why
	return nil
}

type sendFunc func(ctx context.Context, chat int64) error

func (f sendFunc) Send(ctx context.Context, chat int64, _ Message) error { return f(ctx, chat) }

func run(t *testing.T, q Queue, send sendFunc) (slept []time.Duration, blocked []int64) {
	t.Helper()
	now := time.Unix(1000, 0)
	r, err := NewRunner(Options{Queue: q, Sender: send, Now: func() time.Time { return now },
		Sleep:   func(_ context.Context, d time.Duration) { slept = append(slept, d) },
		Blocked: func(_ context.Context, u int64) error { blocked = append(blocked, u); return nil },
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Drive(context.Background()); err != nil {
		t.Fatal(err)
	}
	return slept, blocked
}

func TestSendsArePacedToTwentyASecond(t *testing.T) {
	slept, _ := run(t, newQueue(1, 2, 3), func(context.Context, int64) error { return nil })
	if len(slept) != 3 || slept[0] < 50*time.Millisecond {
		t.Fatal(slept)
	}
}

func TestA429IsWaitedOutAndThePersonGetsItOnce(t *testing.T) {
	q, calls := newQueue(1, 2), map[int64]int{}
	slept, _ := run(t, q, func(_ context.Context, u int64) error {
		calls[u]++
		if u == 1 && calls[u] == 1 {
			return &tg.APIError{Code: 429, RetryAfter: 7 * time.Second}
		}
		return nil
	})
	if slept[0] != 7*time.Second+retrySlack || calls[1] != 2 || calls[2] != 1 || q.state[1] != Sent || q.status != Done {
		t.Fatal(slept, calls, q.state)
	}
}

func TestEveryAnswerIsCountedForWhatItIs(t *testing.T) {
	q, calls := newQueue(1, 2, 3, 4, 5, 6), 0
	answers := map[int64]error{
		1: &tg.APIError{Code: 403, Description: "Forbidden: bot was blocked by the user"},
		2: &tg.APIError{Code: 400, Description: "Bad Request: chat not found"},
		3: &tg.APIError{Code: 400, Description: "Bad Request: something"},
		4: &tg.APIError{Code: 502, Description: "Bad Gateway"},
		5: errors.New("connection reset"),
	}
	_, blocked := run(t, q, func(_ context.Context, u int64) error { calls++; return answers[u] })
	want := map[int64]State{1: Blocked, 2: Blocked, 3: Failed, 4: Unknown, 5: Unknown, 6: Sent}
	for u, s := range want {
		if q.state[u] != s {
			t.Error(u, q.state[u], "want", s)
		}
	}
	if calls != 6 || len(blocked) != 2 {
		t.Fatal("never twice", calls, blocked)
	}
}

func TestAnUnreachableTelegramPausesInsteadOfSpendingEveryone(t *testing.T) {
	users := make([]int64, 50)
	for i := range users {
		users[i] = int64(i + 1)
	}
	q, calls := newQueue(users...), 0
	run(t, q, func(context.Context, int64) error { calls++; return tg.ErrNetwork })
	if calls != maxUnclear || q.status != Paused || q.reason != reasonDown {
		t.Fatal(calls, q.status, q.reason)
	}
}

func TestARefusedBotPausesWithoutLosingAnyone(t *testing.T) {
	q := newQueue(1, 2)
	run(t, q, func(context.Context, int64) error { return &tg.APIError{Code: 401} })
	if q.status != Paused || q.state[1] != Pending || q.state[2] != Pending {
		t.Fatal(q.status, q.state)
	}
}

func TestAClaimLeftByACrashIsNeverSentAgain(t *testing.T) {
	q := newQueue(1, 2)
	q.state[1] = Sending // the process died between Telegram and the record
	var got []int64
	run(t, q, func(_ context.Context, u int64) error { got = append(got, u); return nil })
	if len(got) != 1 || got[0] != 2 || q.state[1] != Unknown || q.status != Done {
		t.Fatal(got, q.state)
	}
}

func TestAMessageIsCheckedBeforeItIsAccepted(t *testing.T) {
	bad := []Message{{}, {Text: " "}, {Text: "x", ButtonTitle: "a"}, {Text: "x", ButtonURL: "https://a"},
		{Text: "x", ButtonTitle: "a", ButtonURL: "javascript:alert(1)"}, {Text: string(make([]rune, MaxText+1))}}
	for _, m := range bad {
		if m.Check() == nil {
			t.Errorf("accepted %.20q %q", m.Text, m.ButtonURL)
		}
	}
	if (Message{Text: "سلام", ButtonTitle: "کانال", ButtonURL: "https://t.me/x"}).Check() != nil {
		t.Fatal("a good message refused")
	}
}
