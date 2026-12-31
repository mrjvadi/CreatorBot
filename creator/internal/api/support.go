package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/store"
)

// Support operations on one customer bot (platform-contracts/creator/v1
// support.go): check it, restart it, find it by name. A token is opened only
// to ask Telegram about its own bot and never leaves this file.

const (
	// supportEvery is how often one instance may be checked, or restarted.
	supportEvery = time.Minute
	// checkBudget bounds a whole check; a step that does not finish is unknown.
	checkBudget = 10 * time.Second
	// reportFresh is how old the server's last report may be to be believed.
	reportFresh = time.Minute
	// backlog and deliveryRecent judge a webhook from Telegram's side.
	backlog        = 100
	deliveryRecent = 10 * time.Minute
	// monitorService may restart although it is not an operator: its group
	// bot is used only by the people the platform listed.
	monitorService = "monitor"
)

// SupportAgents is what support asks a server.
type SupportAgents interface {
	Status(ctx context.Context, serverID, instanceID string) (purchase.Status, error)
	Restart(ctx context.Context, key, serverID, instanceID string) error
}

// restartAction is a restart's word in the panel's audit log.
const restartAction = "bot.restart"

// SupportStore is what support reads and writes that the API does not.
type SupportStore interface {
	AddPanelAudit(ctx context.Context, e creatorv1.PanelAuditEntry) error
	PurchaseForInstanceSettings(ctx context.Context, instanceID string) ([]byte, error)
	InstanceByUsername(ctx context.Context, username string) (instance.ID, error)
	InstanceNames(ctx context.Context, ids []string) ([]creatorv1.InstanceName, error)
}

// Support answers svc.v1.creator.instance.{check,restart,find,names}.
type Support struct {
	api          *API
	store        SupportStore
	agents       SupportAgents
	telegramBase string

	mu   sync.Mutex
	last map[string]time.Time // operation/instance → when it was last done
}

// NewSupport wires support onto the API. telegramBase is empty for Telegram.
func NewSupport(a *API, st SupportStore, agents SupportAgents, telegramBase string) *Support {
	return &Support{api: a, store: st, agents: agents, telegramBase: telegramBase, last: map[string]time.Time{}}
}

// once reserves op on an instance for this minute.
func (s *Support) once(op, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.api.now()
	for k, t := range s.last {
		if now.Sub(t) >= supportEvery {
			delete(s.last, k)
		}
	}
	if _, ok := s.last[op+"/"+id]; ok {
		return because(CodeFailedPrecondition, creatorv1.ReasonTooSoon, "%s: once a minute per bot", op)
	}
	s.last[op+"/"+id] = now
	return nil
}

// Find answers svc.v1.creator.instance.find.
func (s *Support) Find(ctx context.Context, req creatorv1.FindRequest) (creatorv1.Instance, error) {
	if err := s.api.service(ctx, req.Caller); err != nil {
		return creatorv1.Instance{}, err
	}
	name := strings.TrimPrefix(strings.TrimSpace(req.Username), "@")
	if name == "" {
		return creatorv1.Instance{}, fault(CodeInvalidArgument, "username is required")
	}
	id, err := s.store.InstanceByUsername(ctx, name)
	if err != nil {
		return creatorv1.Instance{}, s.api.storeErr("find bot", err)
	}
	o, err := s.api.owned(ctx, string(id), "")
	if err != nil {
		return creatorv1.Instance{}, err
	}
	return s.api.instanceView(o), nil
}

// Names answers svc.v1.creator.instance.names. It says who owns any bot, so
// only operators and the monitor may ask.
func (s *Support) Names(ctx context.Context, req creatorv1.NamesRequest) (creatorv1.NamesReply, error) {
	var zero creatorv1.NamesReply
	if err := s.monitorOrOperator(ctx, req.Caller); err != nil {
		return zero, err
	}
	if len(req.Instances) > creatorv1.MaxNames {
		return zero, fault(CodeInvalidArgument, "at most %d instances", creatorv1.MaxNames)
	}
	items, err := s.store.InstanceNames(ctx, req.Instances)
	if err != nil {
		return zero, s.api.storeErr("name bots", err)
	}
	return creatorv1.NamesReply{Items: items}, nil
}

func (s *Support) monitorOrOperator(ctx context.Context, c creatorv1.Caller) error {
	if err := s.api.service(ctx, c); err != nil {
		return err
	}
	if c.ServiceID == monitorService {
		return nil
	}
	return s.api.operator(ctx, c)
}

// Restart answers svc.v1.creator.instance.restart.
func (s *Support) Restart(ctx context.Context, req creatorv1.RestartRequest) (creatorv1.Instance, error) {
	var zero creatorv1.Instance
	if err := s.api.nilopsOr(ctx, req.Caller, s.monitorOrOperator); err != nil {
		return zero, err
	}
	if req.Instance == "" || req.Operator == "" {
		return zero, fault(CodeInvalidArgument, "instance and operator are required")
	}
	view, err := s.restart(ctx, req)
	s.audit(ctx, req, err)
	return view, err
}

// audit keeps who asked to restart which bot and how it ended, also when it
// was refused. The log is append-only (migration 0034).
func (s *Support) audit(ctx context.Context, req creatorv1.RestartRequest, failed error) {
	after := map[string]any{"by": req.Caller.ServiceID, "accepted": failed == nil}
	var f Fault
	if errors.As(failed, &f) {
		after["refused"] = f.Code
		if f.Reason != "" {
			after["refused"] = f.Reason
		}
	}
	raw, err := json.Marshal(after)
	if err == nil {
		// Recorded even when the caller has stopped waiting.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		err = s.store.AddPanelAudit(ctx, creatorv1.PanelAuditEntry{
			Actor: req.Operator, Action: restartAction, Target: req.Instance, After: raw,
		})
	}
	if err != nil {
		s.api.log.Error("restart not recorded", "instance", req.Instance, "operator", req.Operator, "err", err)
	}
}

func (s *Support) restart(ctx context.Context, req creatorv1.RestartRequest) (creatorv1.Instance, error) {
	var zero creatorv1.Instance
	o, err := s.api.owned(ctx, req.Instance, "")
	if err != nil {
		return zero, err
	}
	if o.Instance.Desired != instance.DesiredRunning || o.Instance.Server == "" {
		return zero, fault(CodeFailedPrecondition, "this bot is not meant to be running")
	}
	if err := s.once("restart", req.Instance); err != nil {
		return zero, err
	}
	key := "rs:" + req.Instance + ":" + s.api.now().UTC().Format(time.RFC3339)
	err = s.agents.Restart(ctx, key, string(o.Instance.Server), req.Instance)
	switch {
	case err == nil:
		return s.api.instanceView(o), nil
	case errorsv1.CodeOf(err) == errorsv1.CodeFailedPrecondition:
		return zero, because(CodeFailedPrecondition, errorsv1.Reason(err), "the server cannot restart this bot now")
	}
	s.api.log.Warn("restart not delivered", "instance", req.Instance, "err", err)
	return zero, fault(CodeUnavailable, "the bot's server did not take the restart")
}

// Check answers svc.v1.creator.instance.check.
func (s *Support) Check(ctx context.Context, req creatorv1.CheckRequest) (creatorv1.CheckReply, error) {
	var zero creatorv1.CheckReply
	if err := s.api.service(ctx, req.Caller); err != nil {
		return zero, err
	}
	if req.Instance == "" {
		return zero, fault(CodeInvalidArgument, "instance is required")
	}
	o, err := s.api.owned(ctx, req.Instance, req.User)
	if err != nil {
		return zero, err
	}
	if err := s.once("check", req.Instance); err != nil {
		return zero, err
	}
	ctx, cancel := context.WithTimeout(ctx, checkBudget)
	defer cancel()

	var health creatorv1.CheckStep
	var telegram [2]creatorv1.CheckStep
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); health = s.health(ctx, o) }()
	go func() { defer wg.Done(); telegram = s.telegram(ctx, req.Instance) }()
	wg.Wait()

	return creatorv1.CheckReply{
		Instance: req.Instance, At: s.api.now(),
		Steps: []creatorv1.CheckStep{
			s.container(o), health, telegram[0], telegram[1],
			step(creatorv1.StepDatabase, creatorv1.ResultUnknown, creatorv1.CodeStepNoSource),
			step(creatorv1.StepActivity, creatorv1.ResultUnknown, creatorv1.CodeStepNoSource),
		},
	}, nil
}

func step(name, result, code string) creatorv1.CheckStep {
	return creatorv1.CheckStep{Step: name, Result: result, Code: code}
}

// observedStep judges what a server says about a container that should run.
func observedStep(name string, o instance.Observed) creatorv1.CheckStep {
	switch o {
	case instance.ObservedRunning:
		return step(name, creatorv1.ResultOK, "")
	case instance.ObservedProvisioning:
		return step(name, creatorv1.ResultUnknown, creatorv1.CodeStepStarting)
	case instance.ObservedFailed:
		return step(name, creatorv1.ResultBad, creatorv1.CodeStepFailed)
	case instance.ObservedStopped, instance.ObservedGone:
		return step(name, creatorv1.ResultBad, creatorv1.CodeStepStopped)
	}
	return step(name, creatorv1.ResultUnknown, creatorv1.CodeStepNoReport)
}

// container is the last heartbeat's word, believed for a minute.
func (s *Support) container(o store.Owned) creatorv1.CheckStep {
	i := o.Instance
	switch {
	case i.Desired != instance.DesiredRunning:
		return step(creatorv1.StepContainer, creatorv1.ResultBad, creatorv1.CodeStepStopped)
	case i.ObservedAt.IsZero() || s.api.now().Sub(i.ObservedAt) > reportFresh:
		return step(creatorv1.StepContainer, creatorv1.ResultUnknown, creatorv1.CodeStepNoReport)
	}
	return observedStep(creatorv1.StepContainer, i.Observed)
}

// health asks the server now; its answer includes the product's health probe.
func (s *Support) health(ctx context.Context, o store.Owned) creatorv1.CheckStep {
	i := o.Instance
	if i.Desired != instance.DesiredRunning || i.Server == "" {
		return step(creatorv1.StepHealth, creatorv1.ResultUnknown, creatorv1.CodeStepStopped)
	}
	st, err := s.agents.Status(ctx, string(i.Server), string(i.ID))
	if err != nil {
		return step(creatorv1.StepHealth, creatorv1.ResultUnknown, creatorv1.CodeStepUnreachable)
	}
	return observedStep(creatorv1.StepHealth, st.Observed)
}

// telegram asks Telegram who the stored token is and how it delivers.
func (s *Support) telegram(ctx context.Context, id string) [2]creatorv1.CheckStep {
	both := func(result, code string) [2]creatorv1.CheckStep {
		return [2]creatorv1.CheckStep{
			step(creatorv1.StepTelegram, result, code),
			step(creatorv1.StepUpdates, creatorv1.ResultUnknown, code),
		}
	}
	client, err := s.botClient(ctx, id)
	if err != nil {
		return both(creatorv1.ResultUnknown, creatorv1.CodeStepNoToken)
	}
	if _, err := client.GetMe(ctx); err != nil {
		var refused *tg.APIError
		if errors.As(err, &refused) && (refused.Code == http.StatusUnauthorized || refused.Code == http.StatusNotFound) {
			return both(creatorv1.ResultBad, creatorv1.CodeStepBadToken)
		}
		return both(creatorv1.ResultUnknown, creatorv1.CodeStepUnreachable)
	}
	out := both(creatorv1.ResultOK, "")
	out[0] = step(creatorv1.StepTelegram, creatorv1.ResultOK, "")
	out[1] = s.updates(ctx, client)
	return out
}

func (s *Support) updates(ctx context.Context, client *tg.Client) creatorv1.CheckStep {
	info, err := client.GetWebhookInfo(ctx)
	switch {
	case err != nil:
		return step(creatorv1.StepUpdates, creatorv1.ResultUnknown, creatorv1.CodeStepUnreachable)
	case info.URL == "":
		return step(creatorv1.StepUpdates, creatorv1.ResultUnknown, creatorv1.CodeStepPolling)
	case info.LastErrorDate > 0 && s.api.now().Sub(time.Unix(info.LastErrorDate, 0)) < deliveryRecent:
		return step(creatorv1.StepUpdates, creatorv1.ResultBad, creatorv1.CodeStepDelivery)
	case info.PendingUpdates > backlog:
		return step(creatorv1.StepUpdates, creatorv1.ResultBad, creatorv1.CodeStepBacklog)
	}
	return step(creatorv1.StepUpdates, creatorv1.ResultOK, "")
}

// botClient opens the instance's stored token into a Telegram client. Its
// errors carry nothing of the token.
func (s *Support) botClient(ctx context.Context, id string) (*tg.Client, error) {
	raw, err := s.store.PurchaseForInstanceSettings(ctx, id)
	if err != nil {
		return nil, errors.New("no stored settings")
	}
	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, errors.New("unreadable settings")
	}
	token, _ := settings[creatorv1.SettingBotToken].(string)
	opts := []tg.Option{tg.WithHTTPClient(&http.Client{Timeout: checkBudget})}
	if s.telegramBase != "" {
		opts = append(opts, tg.WithBase(s.telegramBase))
	}
	return tg.New(token, opts...)
}
