// Package bottoken is how a service follows the token of a platform bot: the
// one the operator saved in the panel, else the one of its environment, and a
// change of either without a restart.
//
// The saved token arrives sealed (platform-contracts pbot/v1) and is opened
// here. Nothing in this package logs or returns a token except Current, which
// the caller hands to Telegram.
package bottoken

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/secretbox"
)

var errNoBus = errors.New("bottoken: no bus")

// Token is the token a service runs with and what is known about its bot.
type Token struct {
	Value string
	// Revision of the saved state it was taken from.
	Revision int64
	// Saved is false for the environment's token.
	Saved bool
	// BotID and Username are zero until Telegram was asked.
	BotID    int64
	Username string
}

// Config builds a Follower. Bot, Service, Fetch and Me are required.
type Config struct {
	Bot     string // pbotv1.Wallet, …
	Service string // one of pbotv1.TokenServices(Bot)
	Env     string // the environment's token; may be empty for a sender
	Box     *secretbox.Box
	Fetch   func(context.Context, pbotv1.TokenRequest) (pbotv1.TokenReply, error)
	Me      func(ctx context.Context, token string) (tg.User, error)
	Log     *slog.Logger
	// Every is how often the service is asked (default 5s).
	Every time.Duration
	// Grace is how long a poller whose token Telegram rejects waits for a new
	// one before it gives up and ends (default 2m).
	Grace time.Duration
	// Verify is how often Telegram is asked whether the running token is still
	// accepted (default 1m).
	Verify time.Duration
}

// Follower holds the current token of one bot.
type Follower struct {
	c Config

	mu      sync.Mutex
	cur     Token
	problem string
	// revoked: Telegram refused the running token; checked is when it was asked.
	revoked bool
	checked time.Time
}

const (
	defaultEvery  = 5 * time.Second
	defaultGrace  = 2 * time.Minute
	askTimeout    = 3 * time.Second
	defaultVerify = time.Minute
	startTries    = 3
)

// New builds a follower that starts on the environment's token.
func New(c Config) *Follower {
	if c.Every <= 0 {
		c.Every = defaultEvery
	}
	if c.Grace <= 0 {
		c.Grace = defaultGrace
	}
	if c.Verify <= 0 {
		c.Verify = defaultVerify
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	if c.Box == nil {
		c.Box = &secretbox.Box{}
	}
	c.Log = c.Log.With("platform_bot", c.Bot)
	return &Follower{c: c, cur: Token{Value: c.Env}}
}

// Current is the token to use now.
func (f *Follower) Current() Token {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cur
}

// Start takes the saved token before anything runs. When the service does not
// answer, the environment's token stays.
func (f *Follower) Start(ctx context.Context) Token {
	for range startTries {
		if _, err := f.refresh(ctx); err == nil || ctx.Err() != nil {
			break
		}
	}
	return f.Current()
}

// Watch asks until ctx ends and calls changed, one call at a time, after the
// token changed.
func (f *Follower) Watch(ctx context.Context, changed func(Token)) {
	t := time.NewTicker(f.c.Every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if ok, err := f.refresh(ctx); err != nil {
			f.c.Log.Debug("the token service did not answer", "err", err)
		} else if ok {
			changed(f.Current())
		}
	}
}

// refresh reports what runs, and takes the token the service holds when it is
// another one and Telegram accepts it. It returns whether it changed.
func (f *Follower) refresh(ctx context.Context) (bool, error) {
	f.identify(ctx)
	f.verify(ctx)
	f.mu.Lock()
	cur, problem := f.cur, f.problem
	if problem == "" && f.revoked {
		problem = pbotv1.TokenRevoked
	}
	f.mu.Unlock()
	actx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	reply, err := f.c.Fetch(actx, pbotv1.TokenRequest{Service: f.c.Service, BotID: cur.BotID,
		Username: cur.Username, Saved: cur.Saved, Revision: cur.Revision, Problem: problem, NoEnv: f.c.Env == ""})
	if err != nil {
		return false, err
	}
	next := Token{Value: f.c.Env, Revision: reply.Revision}
	if len(reply.Sealed) > 0 {
		value, err := f.c.Box.Open(reply.Sealed, pbotv1.TokenAAD(f.c.Bot))
		if err != nil {
			f.fail(pbotv1.TokenCannotOpen, "the saved token cannot be opened: check PLATFORMBOT_TOKEN_KEY", err)
			return false, nil
		}
		next.Value, next.Saved = value, true
	}
	return f.take(ctx, next), nil
}

// take makes next the current token if it can be used.
func (f *Follower) take(ctx context.Context, next Token) bool {
	cur := f.Current()
	if next.Value == cur.Value {
		f.mu.Lock()
		f.cur.Revision, f.cur.Saved, f.problem = next.Revision, next.Saved, ""
		f.mu.Unlock()
		return false
	}
	if next.Value == "" {
		// Nothing saved and nothing in the environment: there is no bot now.
		f.use(next)
		f.c.Log.Warn("no bot token any more: the saved one was removed and the environment has none")
		return true
	}
	me, err := f.c.Me(ctx, next.Value)
	if err != nil {
		if Rejected(err) {
			f.fail(pbotv1.TokenRejected, "telegram refuses the new token; the old one stays", err)
		}
		return false
	}
	next.BotID, next.Username = me.ID, me.Username
	f.use(next)
	f.c.Log.Info("the bot token changed", "bot_id", me.ID, "username", me.Username, "saved", next.Saved)
	return true
}

// use makes t the current token.
func (f *Follower) use(t Token) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cur, f.problem, f.revoked, f.checked = t, "", false, time.Now()
}

// verify asks now and then whether Telegram still accepts the running token:
// a sender would not notice by itself.
func (f *Follower) verify(ctx context.Context) {
	f.mu.Lock()
	cur, due := f.cur, time.Since(f.checked) >= f.c.Verify
	f.mu.Unlock()
	if !due || cur.Value == "" {
		return
	}
	_, err := f.c.Me(ctx, cur.Value)
	if err != nil && !Rejected(err) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cur.Value == cur.Value {
		f.revoked, f.checked = err != nil, time.Now()
	}
}

// identify learns who the running token is, once.
func (f *Follower) identify(ctx context.Context) {
	cur := f.Current()
	if cur.BotID != 0 || cur.Value == "" {
		return
	}
	me, err := f.c.Me(ctx, cur.Value)
	if err != nil {
		return // asked again next time
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cur.Value == cur.Value {
		f.cur.BotID, f.cur.Username, f.checked = me.ID, me.Username, time.Now()
	}
}

func (f *Follower) fail(problem, what string, err error) {
	f.mu.Lock()
	said := f.problem == problem
	f.problem = problem
	f.mu.Unlock()
	if !said {
		f.c.Log.Error(what, "err", err)
	}
}

// Rejected reports that Telegram does not accept the token.
func Rejected(err error) bool {
	var api *tg.APIError
	return errors.Is(err, tg.ErrTokenRejected) ||
		errors.As(err, &api) && (api.Code == 401 || api.Code == 404)
}
