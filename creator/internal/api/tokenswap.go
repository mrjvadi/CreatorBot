package api

import (
	"context"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// TokenSwaps is the slice of storage «تعویض ربات» needs (internal/tokenswap,
// migration 0023).
type TokenSwaps interface {
	InstanceToken(ctx context.Context, user, instanceID string, now time.Time, maxPerDay int) (creatorv1.InstanceToken, error)
	StartTokenSwap(ctx context.Context, user, instanceID, username, token, key string, now time.Time, maxPerDay int) (creatorv1.InstanceToken, error)
}

// InstanceToken answers svc.v1.creator.instance.token: the bot an instance
// serves now and its token changes. The user is required: this is the
// customer's own business, never an operator's.
func (a *API) InstanceToken(ctx context.Context, req creatorv1.InstanceRequest) (creatorv1.InstanceToken, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.InstanceToken{}, err
	}
	if req.Instance == "" || !strings.HasPrefix(req.User, "user:") {
		return creatorv1.InstanceToken{}, fault(CodeInvalidArgument, "instance and user are required")
	}
	out, err := a.store.InstanceToken(ctx, req.User, req.Instance, a.now(), a.cfg.TokenChangesPerDay)
	if err != nil {
		return creatorv1.InstanceToken{}, a.rolloutErr("instance token", err)
	}
	return out, nil
}

// InstanceTokenSet answers svc.v1.creator.instance.token.set: the owner runs
// their bot under another Telegram token. Ownership and every refusal are
// decided in one transaction (store.StartTokenSwap); the agent does the swap
// and puts the old token back if the new container does not come up healthy.
//
// The token is a secret: it is never in an error, a log line or a reply. The
// only record of the change is the token_swaps row (who, which instance, from
// and to which bot, when, how it ended), which is also the audit.
func (a *API) InstanceTokenSet(ctx context.Context, req creatorv1.SetInstanceToken) (creatorv1.InstanceToken, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.InstanceToken{}, err
	}
	if err := req.Validate(); err != nil { // its errors never carry the token
		return creatorv1.InstanceToken{}, because(CodeInvalidArgument, creatorv1.ReasonBadToken, "%v", err)
	}
	out, err := a.store.StartTokenSwap(ctx, req.User, req.Instance, req.Username, req.Token, req.Key, a.now(), a.cfg.TokenChangesPerDay)
	if err != nil {
		return creatorv1.InstanceToken{}, a.rolloutErr("set instance token", err)
	}
	if out.InFlight != nil {
		a.log.Info("customer token change", "instance", req.Instance, "user", req.User,
			"swap", out.InFlight.ID, "from", out.InFlight.FromUsername, "to", out.InFlight.ToUsername)
	}
	return out, nil
}
