package pbotcast

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"

	"github.com/mrjvadi/products/kit/broadcast"
)

func TestAServiceThatIsAwayOrASlowReportIsSurvived(t *testing.T) {
	tries := 0
	q := NewQueue(Calls{
		Claim: func(ctx context.Context, c pbotv1.BroadcastClaim) (pbotv1.BroadcastClaimReply, error) {
			if c.Op == pbotv1.OpClaim {
				// a stopping bot still hears who it was given
				return pbotv1.BroadcastClaimReply{Found: true, User: 7}, ctx.Err()
			}
			return pbotv1.BroadcastClaimReply{}, errors.New("nobody answers")
		},
		Settle: func(context.Context, pbotv1.BroadcastSettle) (pbotv1.BroadcastSettleReply, error) {
			if tries++; tries < settleTries {
				return pbotv1.BroadcastSettleReply{}, errors.New("lost")
			}
			return pbotv1.BroadcastSettleReply{}, nil
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	if _, found, err := q.Running(context.Background()); found || err != nil {
		t.Fatal(found, err)
	}
	stopped, stop := context.WithCancel(context.Background())
	stop()
	if user, found, err := q.Claim(stopped, 1); user != 7 || !found || err != nil {
		t.Fatal(user, found, err)
	}
	if err := q.Settle(context.Background(), 1, 7, broadcast.Sent); err != nil || tries != settleTries {
		t.Fatal(err, tries)
	}
}
