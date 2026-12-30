// Package pbot is how a platform bot lives with switches it does not store: a
// copy of its configuration fetched from platformbots, kept when the service
// is away, and the one gate in front of its handlers.
package pbot

import (
	"context"
	_ "embed"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"
)

// Gate says which switch closes which route of one bot (botkit.Router.Routes,
// and "step:<flow>"). A route is in Keys or in Exempt, never both: the bot's
// coverage test refuses a route in neither.
type Gate struct {
	// Keys maps a route to the switch that closes it. pbotv1.KeyActive is for
	// a route only "bot stopped" closes; every other switch also closes when
	// the bot is stopped.
	Keys map[string]string
	// Exempt routes are never closed; the value says why.
	Exempt map[string]string
}

// Cache keeps the last configuration received, so that a restart while the
// service is away does not reopen what was switched off. redisx.Client is one.
type Cache interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
}

// Client holds one bot's configuration. The zero value of a nil Client is the
// defaults, so tests and a bot without the service behave as before.
type Client struct {
	bot    string
	log    *slog.Logger
	fetch  func(context.Context) (pbotv1.ConfigReply, error)
	gate   func(context.Context, int64) (pbotv1.GateReply, error)
	report func(user int64)
	cache  Cache
	// declaration goes with every question (Declare).
	declaration atomic.Pointer[json.RawMessage]

	mu     sync.RWMutex
	config pbotv1.ConfigReply // Features nil until something was received
	heard  bool               // the service answered since this start
	lost   bool               // contact is down, and that was said

	seenMu sync.Mutex
	seen   map[int64]time.Time
}

const (
	refreshEvery = 30 * time.Second
	seenEvery    = time.Hour
	seenMax      = 50_000
	fetchTimeout = 3 * time.Second
	gateTimeout  = 4 * time.Second
	// retryEvery paces the fetches until the first one succeeds.
	retryEvery = 2 * time.Second
	cacheKey   = "pbot:config"
)

// New builds a client over the given calls (Connect for NATS).
func New(bot string, fetch func(context.Context) (pbotv1.ConfigReply, error), report func(user int64), log *slog.Logger) *Client {
	if log == nil {
		log = slog.Default()
	}
	return &Client{bot: bot, fetch: fetch, report: report, log: log, seen: map[int64]time.Time{}}
}

// WithGate sets the call that asks whether a person still has channels to join.
func (c *Client) WithGate(gate func(context.Context, int64) (pbotv1.GateReply, error)) *Client {
	c.gate = gate
	return c
}

// Declare sends what the bot's screens and buttons are with every question
// from now on.
func (c *Client) Declare(declaration json.RawMessage) {
	if c != nil {
		c.declaration.Store(&declaration)
	}
}

// Arrangement is how the operator arranged the buttons, nil for as declared.
// The result is shared and must not be changed.
func (c *Client) Arrangement() *pbotv1.Arrangement {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.config.Buttons
}

// Remember loads what was kept and keeps every later change there. Call it
// before the first Refresh. A value that cannot be read is ignored.
func (c *Client) Remember(ctx context.Context, cache Cache) {
	c.cache = cache
	raw, err := cache.Get(ctx, cacheKey)
	if err != nil || raw == "" {
		return // nothing kept yet
	}
	var kept pbotv1.ConfigReply
	if err := json.Unmarshal([]byte(raw), &kept); err != nil || kept.Features == nil {
		c.log.Warn("switches: the kept state cannot be read; using the defaults until the service answers")
		return
	}
	c.mu.Lock()
	c.config = kept
	c.mu.Unlock()
}

// Connect starts from what cache kept, fetches now and goes on until ctx ends:
// every 2 seconds until the service answers, then every 30. A bot listens only
// on its own inbox, so there is no change event. A service that is not there is
// not an error. secret is the bot's SERVICE_HMAC_SECRET.
func Connect(ctx context.Context, conn *natsx.Conn, bot, secret string, cache Cache, log *slog.Logger) *Client {
	id := pbotv1.Service(bot)
	caller := pbotv1.Caller{ServiceID: id, ServiceKey: servicekey.Derive(secret, id)}
	var c *Client
	c = New(bot, func(ctx context.Context) (pbotv1.ConfigReply, error) {
		req := pbotv1.ConfigRequest{Caller: caller}
		if d := c.declaration.Load(); d != nil {
			req.Declaration = *d
		}
		return natsx.Request[pbotv1.ConfigRequest, pbotv1.ConfigReply](ctx, conn, pbotv1.SubjConfig(bot), req)
	}, nil, log)
	c.gate = func(ctx context.Context, user int64) (pbotv1.GateReply, error) {
		return natsx.Request[pbotv1.GateRequest, pbotv1.GateReply](ctx, conn, pbotv1.SubjGate(bot), pbotv1.GateRequest{Caller: caller, User: user})
	}
	c.report = func(user int64) {
		if err := conn.Publish(ctx, pbotv1.SubjSeen(bot), pbotv1.Seen{Caller: caller, User: user}); err != nil {
			c.log.Debug("reporting a seen user", "err", err)
		}
	}
	if cache != nil {
		c.Remember(ctx, cache)
	}
	c.Refresh(ctx)
	go c.poll(ctx, retryEvery, refreshEvery)
	return c
}

// poll refreshes every fast until the service has answered once, then every slow.
func (c *Client) poll(ctx context.Context, fast, slow time.Duration) {
	for {
		wait := slow
		c.mu.RLock()
		if !c.heard {
			wait = fast
		}
		c.mu.RUnlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		c.Refresh(ctx)
	}
}

// Refresh reads the configuration once; a failure keeps what is known. Losing
// the service is said once, and so is finding it again.
func (c *Client) Refresh(ctx context.Context) {
	fctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	got, err := c.fetch(fctx)
	if err != nil || got.Features == nil {
		c.mu.Lock()
		first := !c.lost
		c.lost = true
		c.mu.Unlock()
		if first && ctx.Err() == nil {
			c.log.Warn("switches: platformbots cannot be reached; keeping the last known state")
		}
		return
	}
	c.mu.Lock()
	back, changed := c.lost, c.config.Join != got.Join || !maps.Equal(c.config.Features, got.Features) ||
		version(c.config.Buttons) != version(got.Buttons)
	c.config, c.heard, c.lost = got, true, false
	c.mu.Unlock()
	if back {
		c.log.Warn("switches: platformbots answers again")
	}
	if changed {
		c.keep(ctx, got)
	}
}

func (c *Client) keep(ctx context.Context, got pbotv1.ConfigReply) {
	if c.cache == nil {
		return
	}
	raw, err := json.Marshal(got)
	if err == nil {
		err = c.cache.Set(ctx, cacheKey, string(raw), 0)
	}
	if err != nil {
		c.log.Warn("switches: the state could not be kept for the next start", "err", err)
	}
}

// version tells two arrangements apart; none is zero.
func version(a *pbotv1.Arrangement) int64 {
	if a == nil {
		return 0
	}
	return a.Version
}

// On reports whether a switch is on.
func (c *Client) On(key string) bool {
	if c != nil {
		c.mu.RLock()
		defer c.mu.RUnlock()
		if v, ok := c.config.Features[key]; ok {
			return v
		}
	}
	return pbotv1.Default(key)
}

// Seen reports a user, at most once an hour each.
func (c *Client) Seen(user int64) {
	if c == nil || c.report == nil || user <= 0 {
		return
	}
	now := time.Now()
	c.seenMu.Lock()
	if now.Sub(c.seen[user]) < seenEvery {
		c.seenMu.Unlock()
		return
	}
	if len(c.seen) >= seenMax {
		clear(c.seen)
	}
	c.seen[user] = now
	c.seenMu.Unlock()
	c.report(user)
}

//go:embed lang/fa.json
var catalogue []byte

// What a closed route and the join wall say, and the label of the button that sends a confirmed
// payment again (no switch closes it).
var (
	words         = messages()
	TextOff       = words["pbot.off"]
	TextStopped   = words["pbot.stopped"]
	TextAgain     = words["pbot.again"]
	TextJoin      = words["pbot.join"]
	TextJoined    = words["pbot.joined"]
	TextNotJoined = words["pbot.not_joined"]
	TextThanks    = words["pbot.thanks"]
)

// messages reads the embedded catalogue; a broken one is a build mistake.
func messages() map[string]string {
	var file struct {
		Messages map[string]string `json:"messages"`
	}
	if err := json.Unmarshal(catalogue, &file); err != nil {
		panic("pbot: lang/fa.json: " + err.Error())
	}
	return file.Messages
}

// Closed is the text for a route that is closed now, or "".
func (c *Client) Closed(g Gate, route string) string {
	key, ok := g.Keys[route]
	switch {
	case !ok:
		return ""
	// Taking money out stays open when the bot is stopped; only its own
	// switch closes it.
	case key != pbotv1.KeyWithdraw && !c.On(pbotv1.KeyActive):
		return TextStopped
	case !c.On(key):
		return TextOff
	}
	return ""
}

// Guard is the botkit.Router guard of a bot: it records the user, refuses a
// closed route (dropping the flow the user was in) and puts the join wall in
// front of a walled one.
func (c *Client) Guard(g Gate) func(*botkit.Ctx, string) (bool, error) {
	return func(x *botkit.Ctx, route string) (bool, error) {
		c.Seen(x.UserID)
		text := c.Closed(g, route)
		if text == "" {
			return c.Wall(x, g, route)
		}
		if x.Callback != nil {
			return true, x.Answer(text, true)
		}
		_ = x.ClearFlow()
		return true, x.Reply(text, botkit.RemoveKb())
	}
}

// CbJoined is the callback of the wall's "I joined" button; a bot registers it
// with Rejoin and exempts it.
const CbJoined = "jn:"

// ScreenJoin names the wall's keyboard (botkit.Kb.Screen).
const ScreenJoin = "join"

// behind is what the person has still to join before route, or nil. No answer
// from the service lets them through.
func (c *Client) behind(ctx context.Context, g Gate, route string, user int64) []pbotv1.GateItem {
	if c == nil || c.gate == nil || !pbotv1.JoinWalled(g.Keys[route]) {
		return nil
	}
	c.mu.RLock()
	ask := c.config.Join
	c.mu.RUnlock()
	if !ask {
		return nil
	}
	return c.missing(ctx, user)
}

func (c *Client) missing(ctx context.Context, user int64) []pbotv1.GateItem {
	ctx, cancel := context.WithTimeout(ctx, gateTimeout)
	defer cancel()
	r, err := c.gate(ctx, user)
	if err != nil {
		c.log.Debug("forced join: no answer, letting the person through", "err", err)
		return nil
	}
	if r.Open {
		return nil
	}
	return r.Items
}

// Wall shows the channels to join when they stand before route; handled true
// means the update is done with.
func (c *Client) Wall(x *botkit.Ctx, g Gate, route string) (bool, error) {
	items := c.behind(x.Context(), g, route, x.UserID)
	if len(items) == 0 {
		return false, nil
	}
	kb := JoinKb(items)
	if x.Callback != nil {
		if err := x.Answer("", false); err != nil {
			c.log.Debug("forced join: answering the press", "err", err)
		}
	} else {
		_ = x.ClearFlow()
	}
	return true, x.Reply(TextJoin, kb)
}

// JoinKb is the wall's keyboard: a link per channel and "I joined".
func JoinKb(items []pbotv1.GateItem) *botkit.Kb {
	kb := botkit.NewKb().Screen(ScreenJoin)
	for _, it := range items {
		kb.Row(botkit.URLBtn(it.Title, it.URL))
	}
	return kb.Row(botkit.BtnPrimary(TextJoined, CbJoined))
}

// Rejoin handles "I joined": it asks again and, when nothing is left, goes on
// with home.
func (c *Client) Rejoin(x *botkit.Ctx, home botkit.Handler) error {
	if c != nil && c.gate != nil && len(c.missing(x.Context(), x.UserID)) > 0 {
		return x.Answer(TextNotJoined, true)
	}
	if err := x.Answer(TextThanks, false); err != nil {
		return err
	}
	return home(x)
}

// Uncovered lists what is wrong with a gate for a router: a route with neither
// a switch nor an exemption, an entry for a route that does not exist, or a
// key that is not this bot's. flows are the bot's conversation steps.
func Uncovered(bot string, r *botkit.Router, flows []string, g Gate) []string {
	var routes []string
	for _, route := range r.Routes() {
		if route != "step" {
			routes = append(routes, route)
		}
	}
	for _, f := range flows {
		routes = append(routes, "step:"+f)
	}
	var out []string
	for _, route := range routes {
		_, keyed := g.Keys[route]
		why, exempt := g.Exempt[route]
		switch {
		case keyed == exempt:
			out = append(out, "needs exactly one of a switch and an exemption: "+route)
		case exempt && len(why) < 10:
			out = append(out, "an exemption needs its reason: "+route)
		}
	}
	used := map[string]bool{pbotv1.KeyCustomEmoji: true, pbotv1.KeyActive: true, pbotv1.KeyForceJoin: true,
		pbotv1.KeyBroadcast:  true, // closes the send loop, not a route
		pbotv1.KeyRichPages:  true, // picks the form of a page, closes nothing
		pbotv1.KeyOwnButtons: true} // drops the operator's own buttons
	for route, key := range g.Keys {
		used[key] = true
		if !slices.Contains(routes, route) {
			out = append(out, "gated but not registered: "+route)
		}
		if !slices.Contains(pbotv1.Keys(bot), key) {
			out = append(out, "not a switch of this bot: "+key)
		}
	}
	for route := range g.Exempt {
		if !slices.Contains(routes, route) {
			out = append(out, "exempt but not registered: "+route)
		}
	}
	for _, key := range pbotv1.Keys(bot) {
		if !used[key] {
			out = append(out, "a switch that closes nothing: "+key)
		}
	}
	slices.Sort(out)
	return out
}
