package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"time"

	"github.com/gotd/td/telegram"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"

	"github.com/mrjvadi/tgagent/internal/accounts"
	"github.com/mrjvadi/tgagent/internal/agent"
	"github.com/mrjvadi/tgagent/internal/audit"
	"github.com/mrjvadi/tgagent/internal/connect"
	"github.com/mrjvadi/tgagent/internal/guard"
	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/policy"
	"github.com/mrjvadi/tgagent/internal/remote"
	"github.com/mrjvadi/tgagent/internal/toolerr"
	"github.com/mrjvadi/tgagent/internal/vault"
)

// errNoSession is shown when mcp/call run before login.
var errNoSession = errors.New("no Telegram session. The owner must run `tgagent login --account NAME` once in their own terminal (the login code and password are never handled by this server)")

// runner is what mcp and call execute tools on: a local connection or the daemon.
type runner interface {
	Tools() []agent.ToolInfo
	Call(ctx context.Context, name string, raw json.RawMessage) (any, *toolerr.Error)
}

// apiCreds returns api_id/api_hash from env, falling back to the encrypted
// file saved at login.
func apiCreds(h home.Home, key []byte) (int, string, error) {
	if idStr, hash := os.Getenv("TG_API_ID"), os.Getenv("TG_API_HASH"); idStr != "" || hash != "" {
		id, err := strconv.Atoi(idStr)
		if err != nil || id <= 0 || hash == "" {
			return 0, "", errors.New("TG_API_ID must be a positive integer and TG_API_HASH must be set")
		}
		return id, hash, nil
	}
	if key != nil {
		id, hash, ok, err := vault.LoadCreds(h, key)
		if err != nil {
			return 0, "", err
		}
		if ok {
			return id, hash, nil
		}
	}
	return 0, "", errors.New("TG_API_ID and TG_API_HASH are not set (get them at https://my.telegram.org)")
}

func openStore() (accounts.Store, error) {
	s, err := accounts.NewStore()
	if err != nil {
		return s, err
	}
	if _, err := os.Stat(s.Root.Dir); err == nil {
		if err := s.Root.CheckDir(); err != nil {
			return s, err
		}
	}
	return s, nil
}

// resolveAccount picks the account for a command (flag, TGAGENT_ACCOUNT, or the only one).
func resolveAccount(flagName string) (string, home.Home, error) {
	s, err := openStore()
	if err != nil {
		return "", home.Home{}, err
	}
	name, h, err := s.Resolve(flagName)
	if err != nil {
		return "", h, err
	}
	return name, h, h.CheckDir()
}

// withRunner runs fn on the daemon when NATS_URL is set, else on a local connection.
func withRunner(ctx context.Context, account string, fn func(ctx context.Context, r runner) error) error {
	if os.Getenv("NATS_URL") != "" {
		return withRemote(ctx, account, fn)
	}
	return withAgent(ctx, account, func(ctx context.Context, a *agent.Agent) error { return fn(ctx, a) })
}

// withRemote talks to tgagentd with the tgagent-client NATS identity.
func withRemote(ctx context.Context, account string, fn func(ctx context.Context, r runner) error) error {
	if account == "" {
		account = os.Getenv("TGAGENT_ACCOUNT")
	}
	if !tgagentv1.ValidAccountName(account) {
		return errors.New("remote mode needs --account NAME (or TGAGENT_ACCOUNT) naming an account of the daemon")
	}
	id := os.Getenv("TGAGENT_SERVICE_ID")
	if id == "" {
		id = "tgagent-mcp"
	}
	key := os.Getenv("TGAGENT_SERVICE_KEY")
	if key == "" {
		master := os.Getenv("SERVICE_HMAC_SECRET")
		if master == "" {
			return errors.New("remote mode needs TGAGENT_SERVICE_KEY (or SERVICE_HMAC_SECRET to derive it)")
		}
		key = servicekey.Derive(master, id)
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	conn, err := natsx.Connect(os.Getenv("NATS_URL"), "tgagent-client", log, natsx.WithEnvAuth())
	if err != nil {
		return fmt.Errorf("cannot connect to NATS: %w", err)
	}
	defer conn.Close()
	return fn(ctx, remote.New(conn, tgagentv1.Caller{ServiceID: id, ServiceKey: key}, account))
}

// withAgent connects locally with the stored session of one account and runs
// fn. It holds the account's lock for the whole time.
func withAgent(ctx context.Context, account string, fn func(ctx context.Context, a *agent.Agent) error) error {
	s, err := openStore()
	if err != nil {
		return err
	}
	if _, statErr := os.Stat(s.Root.Dir); errors.Is(statErr, os.ErrNotExist) {
		return errNoSession
	}
	name, h, err := resolveAccount(account)
	if err != nil {
		return err
	}
	_ = name
	if !vault.Exists(h) {
		return errNoSession
	}
	lock, err := h.Lock()
	if err != nil {
		return err
	}
	defer lock.Close()

	pol, err := policy.Load(h)
	if err != nil {
		return err
	}
	key, err := vault.LoadKey(h, false)
	if err != nil {
		return err
	}
	store, err := vault.NewStore(h, key)
	if err != nil {
		return err
	}
	apiID, apiHash, err := apiCreds(h, key)
	if err != nil {
		return err
	}
	client, err := connect.NewClient(connect.Options{APIID: apiID, APIHash: apiHash, Store: store, Proxy: accounts.EffectiveProxy(h)})
	if err != nil {
		return err
	}
	return client.Run(ctx, func(ctx context.Context) error {
		return serve(ctx, client, h, pol, store.UserID(), fn)
	})
}

func serve(ctx context.Context, client *telegram.Client, h home.Home, pol policy.Policy, boundUID int64, fn func(context.Context, *agent.Agent) error) error {
	st, err := client.Auth().Status(ctx)
	if err != nil {
		return fmt.Errorf("cannot reach Telegram: %w", err)
	}
	if !st.Authorized {
		return errors.New("the saved session is no longer valid on Telegram; run `tgagent logout --local` then `tgagent login`")
	}
	me, err := client.Self(ctx)
	if err != nil {
		return fmt.Errorf("cannot read own account: %w", err)
	}
	if boundUID != 0 && me.ID != boundUID {
		return errors.New("session belongs to a different account than the one it is bound to; refusing")
	}
	g := guard.New(time.Duration(pol.FloodCapSeconds()) * time.Second)
	a := agent.New(agent.Config{
		RPC:  client.API(),
		Self: agent.SelfInfo{ID: me.ID, Username: me.Username, FirstName: me.FirstName, LastName: me.LastName, Premium: me.Premium},
		PolicyFn: func() policy.Policy {
			p, err := policy.Load(h)
			if err != nil {
				d := []string{}
				return policy.Policy{WriteAllow: &d}
			}
			return p
		},
		Home:       h,
		Guard:      g,
		Recipients: guard.NewRecipients(h, pol.MaxRecipients()),
		Audit:      audit.New(h),
	})
	return fn(ctx, a)
}
