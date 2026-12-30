package daemon

import (
	"context"
	"errors"
	"log/slog"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"

	"github.com/mrjvadi/tgagent/internal/accounts"
	"github.com/mrjvadi/tgagent/internal/agent"
	"github.com/mrjvadi/tgagent/internal/audit"
	"github.com/mrjvadi/tgagent/internal/connect"
	"github.com/mrjvadi/tgagent/internal/guard"
	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/policy"
	"github.com/mrjvadi/tgagent/internal/vault"
)

// GotdConnector connects an account with gotd, decrypting its session with key.
// The client runs in a goroutine for as long as the connection is held.
func GotdConnector(key []byte, policyFn func(home.Home) func() policy.Policy) Connector {
	return func(ctx context.Context, name string, h home.Home) (*Conn, error) {
		apiID, apiHash, ok, err := vault.LoadCreds(h, key)
		if err != nil {
			return nil, errors.New("stored credentials cannot be decrypted")
		}
		if !ok {
			return nil, errorsv1.New(errorsv1.CodeFailedPrecondition, "account is not logged in").WithReason(tgagentv1.ReasonNotLoggedIn)
		}
		store, err := vault.NewStore(h, key)
		if err != nil {
			return nil, errors.New("session cannot be decrypted")
		}
		client, err := connect.NewClient(connect.Options{APIID: apiID, APIHash: apiHash, Store: store, Proxy: accounts.EffectiveProxy(h)})
		if err != nil {
			return nil, err
		}
		runCtx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		ready := make(chan error, 1)
		go func() {
			defer close(done)
			err := client.Run(runCtx, func(c context.Context) error {
				ready <- nil
				<-c.Done()
				return nil
			})
			select {
			case ready <- err:
			default:
			}
		}()
		closeAll := func() {
			cancel()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
		}
		select {
		case err := <-ready:
			if err != nil {
				cancel()
				return nil, err
			}
		case <-ctx.Done():
			closeAll()
			return nil, ctx.Err()
		}
		st, err := client.Auth().Status(ctx)
		if err != nil {
			closeAll()
			return nil, err
		}
		if !st.Authorized {
			closeAll()
			return nil, errorsv1.New(errorsv1.CodeFailedPrecondition, "the saved session is no longer valid").WithReason(tgagentv1.ReasonNotLoggedIn)
		}
		me, err := client.Self(ctx)
		if err != nil {
			closeAll()
			return nil, err
		}
		if uid := store.UserID(); uid != 0 && uid != me.ID {
			closeAll()
			return nil, errors.New("session belongs to a different account than it is bound to")
		}
		polFn := policyFn(h)
		pol := polFn()
		g := guard.New(time.Duration(pol.FloodCapSeconds()) * time.Second)
		// The cap follows the policy and its tags at every FLOOD_WAIT.
		g.FloodCapFn = func() time.Duration { return time.Duration(polFn().FloodCapSeconds()) * time.Second }
		a := agent.New(agent.Config{
			RPC:        client.API(),
			Self:       agent.SelfInfo{ID: me.ID, Username: me.Username, FirstName: me.FirstName, LastName: me.LastName, Premium: me.Premium},
			PolicyFn:   polFn,
			Home:       h,
			Guard:      g,
			Recipients: guard.NewRecipients(h, pol.MaxRecipients()),
			Audit:      audit.New(h),
		})
		return &Conn{
			Agent: a,
			LogOut: func(ctx context.Context) error {
				_, e := client.API().AuthLogOut(ctx)
				return e
			},
			Close: closeAll,
		}, nil
	}
}

// DefaultPolicyFn is the production policy source: re-read on every call.
// It cannot know the daemon's logger, so prefer Daemon.PolicyFn.
func DefaultPolicyFn(h home.Home) func() policy.Policy {
	d := &Daemon{cfg: Config{Log: slog.Default()}}
	return d.policyFn(h)
}

// PolicyFn is the policy source of this daemon's connections: the account's own
// policy plus its tags, re-read on every use.
func (d *Daemon) PolicyFn(h home.Home) func() policy.Policy { return d.policyFn(h) }
