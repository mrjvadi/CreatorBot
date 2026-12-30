package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"net/url"
	"strings"
	"time"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"

	"github.com/mrjvadi/panel/internal/baseprog"
	"github.com/mrjvadi/panel/internal/console"
)

// The owner's AI switch for one bot (aigate/SPEC.md "Instance key"). Switching
// on makes aigate issue the bot's key, which goes from here straight to the
// bot over the signed admin route. The key is never put in a response, a log or
// an error; a bot that does not take it is switched off again.

const (
	// switchTimeout bounds one switch, including handing over the key.
	switchTimeout = 20 * time.Second
	keyRoute      = "/api/ai-key"

	msgAIUnsupported = "این ربات از هوش مصنوعی پشتیبانی نمی‌کند."
	msgAIBotNotReady = "ربات هنوز آماده نیست. وقتی راه افتاد دوباره امتحان کنید."
	msgAIKeyRefused  = "ربات کلید هوش مصنوعی را نپذیرفت و هوش مصنوعی خاموش ماند. چند دقیقه بعد دوباره امتحان کنید."
	msgAIKeyStuck    = "ربات کلید هوش مصنوعی را نپذیرفت و خاموش کردن دوباره هم انجام نشد. هوش مصنوعی را خاموش و دوباره روشن کنید."
)

// botClient never follows a redirect: the body it sends is a secret.
var botClient = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// switchLock serializes the switches of one bot in this process, so two "on"
// requests cannot leave the bot holding a key aigate has already replaced.
func (h *Hub) switchLock(instance string) func() {
	f := fnv.New32a()
	_, _ = f.Write([]byte(instance))
	m := &h.aiLocks[f.Sum32()%uint32(len(h.aiLocks))]
	m.Lock()
	return m.Unlock
}

// ownedBot is the ownership check the other bot pages use: creator answers
// only about the person's own instance.
func (h *Hub) ownedBot(w http.ResponseWriter, r *http.Request, user int64) (creatorv1.Instance, bool) {
	inst, err := h.cfg.Console.Instance(r.Context(), r.PathValue("id"), console.User(user))
	if err != nil {
		h.failFrom(w, err)
		return inst, false
	}
	if !h.aiCapable(inst.Product) {
		failWith(w, http.StatusNotFound, msgAIUnsupported, string(errorsv1.CodeNotFound), "ai_not_supported")
		return inst, false
	}
	return inst, true
}

func (h *Hub) botAI(w http.ResponseWriter, r *http.Request, user int64) {
	inst, ok := h.ownedBot(w, r, user)
	if !ok {
		return
	}
	a, ok := h.ai(w)
	if !ok {
		return
	}
	v, err := a.AIOwnerStatus(r.Context(), aiv1.Owner{Instance: inst.ID, User: console.User(user)})
	if err != nil {
		h.failAI(w, err, false)
		return
	}
	v.Models = baseprog.NonNil(v.Models)
	reply(w, http.StatusOK, v)
}

func (h *Hub) botAISet(w http.ResponseWriter, r *http.Request, user int64) {
	var body struct {
		Enabled        bool  `json:"enabled"`
		DailyLimitNano int64 `json:"daily_limit_nano"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.DailyLimitNano < 0 {
		badField(w, "bad_limit", "the daily limit must not be negative")
		return
	}
	inst, ok := h.ownedBot(w, r, user)
	if !ok {
		return
	}
	a, ok := h.ai(w)
	if !ok {
		return
	}
	defer h.switchLock(inst.ID)()
	// Once started, a switch is finished or undone even if the browser leaves.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), switchTimeout)
	defer cancel()
	s := aiSwitch{h: h, ai: a, user: user, inst: inst,
		req: aiv1.OwnerSetRequest{Owner: aiv1.Owner{Instance: inst.ID, User: console.User(user)},
			Enabled: body.Enabled, DailyLimitNano: body.DailyLimitNano}}
	s.run(ctx, w)
}

// aiSwitch is one change of one bot's switch.
type aiSwitch struct {
	h    *Hub
	ai   console.AI
	user int64
	inst creatorv1.Instance
	req  aiv1.OwnerSetRequest
}

func (s aiSwitch) run(ctx context.Context, w http.ResponseWriter) {
	before, err := s.ai.AIOwnerStatus(ctx, s.req.Owner)
	if err != nil {
		s.h.failAI(w, err, false)
		return
	}
	// Turning on needs a fresh key; a new daily limit on a bot already on does not.
	s.req.NewKey = s.req.Enabled && !before.Enabled
	if s.req.NewKey && s.inst.AdminURL == "" {
		failWith(w, http.StatusConflict, msgAIBotNotReady, string(errorsv1.CodeFailedPrecondition), "bot_not_ready")
		return
	}
	set, err := s.ai.AIOwnerSet(ctx, s.req)
	if err != nil {
		if s.req.NewKey && errorsv1.CodeOf(err) == errorsv1.CodeDeadlineExceeded {
			s.off(ctx) // it may be on with a key nobody received
		}
		s.h.failAI(w, err, true)
		return
	}
	if set.InstanceKey != "" {
		if err := s.h.deliverAIKey(ctx, s.inst, s.user, set.InstanceKey); err != nil {
			s.refused(ctx, w, err)
			return
		}
	}
	s.answer(ctx, w, set)
}

func (s aiSwitch) off(ctx context.Context) bool {
	_, err := s.ai.AIOwnerSet(ctx, aiv1.OwnerSetRequest{Owner: s.req.Owner, DailyLimitNano: s.req.DailyLimitNano})
	if err != nil {
		s.h.log.Error("switch AI back off", "instance", s.inst.ID, "err", err)
	}
	return err == nil
}

func (s aiSwitch) refused(ctx context.Context, w http.ResponseWriter, cause error) {
	s.h.log.Warn("bot did not take its AI key", "instance", s.inst.ID, "err", cause)
	msg, reason := msgAIKeyRefused, "bot_refused_key"
	if !s.off(ctx) {
		msg, reason = msgAIKeyStuck, "bot_refused_key_still_on"
	}
	failWith(w, http.StatusBadGateway, msg, string(errorsv1.CodeUnavailable), reason)
}

// answer is the fresh status after the change; if it cannot be read the change
// still stands and the switch is what was set.
func (s aiSwitch) answer(ctx context.Context, w http.ResponseWriter, set aiv1.OwnerSetReply) {
	v, err := s.ai.AIOwnerStatus(ctx, s.req.Owner)
	if err != nil {
		s.h.log.Warn("read AI status after a switch", "instance", s.inst.ID, "err", err)
		v = aiv1.StatusReply{Enabled: set.Enabled, DailyLimitNano: set.DailyLimitNano, Balance: aiv1.BalanceUnknown}
	}
	v.Models = baseprog.NonNil(v.Models)
	reply(w, http.StatusOK, v)
}

// deliverAIKey hands the instance key to the bot as its owner, through the
// same signed identity the proxy uses. Errors carry the address and status
// only, never the body.
func (h *Hub) deliverAIKey(ctx context.Context, inst creatorv1.Instance, user int64, key string) error {
	target, err := url.Parse(inst.AdminURL)
	if err != nil || target.Host == "" {
		return fmt.Errorf("bot has no admin address")
	}
	now := h.now()
	token, err := panelv1.Sign(h.cfg.Key, panelv1.Identity{Instance: inst.ID, TelegramID: user, IssuedAt: now, ExpiresAt: now.Add(panelv1.TokenTTL)})
	if err != nil {
		return fmt.Errorf("sign identity: %w", err)
	}
	body, err := json.Marshal(map[string]string{"key": key})
	if err != nil {
		return fmt.Errorf("encode key: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimRight(target.String(), "/")+keyRoute, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(panelv1.HeaderIdentity, token)
	req.Header.Set(panelv1.HeaderPrefix, panelv1.PathFor(inst.ID))
	res, err := botClient.Do(req)
	if err != nil {
		return fmt.Errorf("reach bot: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	// Only these two: a page answering 200 to anything else is not the route,
	// and products without it answer 404.
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNoContent {
		return fmt.Errorf("bot answered %d", res.StatusCode)
	}
	return nil
}
