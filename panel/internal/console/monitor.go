package console

import (
	"context"
	"errors"
	"regexp"
	"strings"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
)

// MonitorAdmin is what monitord recorded, and the two things the operator may
// do to one bot, which are creator's. Separate from Console so a console
// without it turns the routes off with 501.
type MonitorAdmin interface {
	MonitorOverview(ctx context.Context) (monitorv1.Overview, error)
	MonitorErrors(ctx context.Context, req monitorv1.ListErrors) (monitorv1.ErrorList, error)
	MonitorError(ctx context.Context, id int64) (monitorv1.ErrorDetail, error)
	MonitorResolve(ctx context.Context, id int64, operator string) (monitorv1.ErrorGroup, error)
	MonitorBot(ctx context.Context, instance string) (monitorv1.Bot, error)
	MonitorAlerts(ctx context.Context, req monitorv1.ListAlerts) (monitorv1.AlertList, error)
	MonitorAck(ctx context.Context, id int64, operator string) (monitorv1.Alert, error)
	MonitorMute(ctx context.Context, id int64, hours int, operator string) (monitorv1.Alert, error)
	MonitorRecipients(ctx context.Context) (monitorv1.Recipients, error)
	SetMonitorRecipients(ctx context.Context, r monitorv1.Recipients, operator string) (monitorv1.Recipients, error)
	MonitorSettings(ctx context.Context) (monitorv1.Settings, error)
	SetMonitorSwitch(ctx context.Context, key string, on bool, operator string) (monitorv1.Settings, error)
	MonitorForget(ctx context.Context, name, operator string) (monitorv1.Forgotten, error)
	MonitorActions(ctx context.Context, limit, offset int) (monitorv1.ActionList, error)

	// InstanceNames is who these bots are; at most creatorv1.MaxNames.
	InstanceNames(ctx context.Context, instances []string) ([]creatorv1.InstanceName, error)
	CheckInstance(ctx context.Context, instance string) (creatorv1.CheckReply, error)
	RestartInstance(ctx context.Context, instance, operator string) (creatorv1.Instance, error)
}

var _ MonitorAdmin = (*Client)(nil)

// Local validation before the wire (LAW-MONITOR-01): the hub validates too,
// but no caller of this client may send a malformed admin command.
var (
	monitorNameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]{0,127}$`)
	monitorSwitchRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	errBadMonitor   = errors.New("monitor: bad argument")
)

func checkID(id int64, operator string) error {
	if id <= 0 || strings.TrimSpace(operator) == "" {
		return errBadMonitor
	}
	return nil
}

func checkPage(limit, offset int) error {
	if limit < 0 || limit > monitorv1.MaxPage || offset < 0 || offset > 10000 {
		return errBadMonitor
	}
	return nil
}

// monitorCaller is the hub's identity the way monitord's contract spells it.
func (c *Client) monitorCaller() agentv1.Caller {
	return agentv1.Caller{ServiceID: c.caller.ServiceID}
}

func (c *Client) MonitorOverview(ctx context.Context) (monitorv1.Overview, error) {
	return ask[monitorv1.Request, monitorv1.Overview](ctx, c, monitorv1.SubjOverview, monitorv1.Request{Caller: c.monitorCaller()})
}

func (c *Client) MonitorErrors(ctx context.Context, req monitorv1.ListErrors) (monitorv1.ErrorList, error) {
	if err := checkPage(req.Limit, req.Offset); err != nil {
		return monitorv1.ErrorList{}, err
	}
	switch req.Status {
	case "", monitorv1.ErrorsOpen, monitorv1.ErrorsResolved, monitorv1.ErrorsAll:
	default:
		return monitorv1.ErrorList{}, errBadMonitor
	}
	req.Caller = c.monitorCaller()
	return ask[monitorv1.ListErrors, monitorv1.ErrorList](ctx, c, monitorv1.SubjErrors, req)
}

func (c *Client) MonitorError(ctx context.Context, id int64) (monitorv1.ErrorDetail, error) {
	if id <= 0 {
		return monitorv1.ErrorDetail{}, errBadMonitor
	}
	return ask[monitorv1.ErrorRef, monitorv1.ErrorDetail](ctx, c, monitorv1.SubjError, monitorv1.ErrorRef{Caller: c.monitorCaller(), ID: id})
}

func (c *Client) MonitorResolve(ctx context.Context, id int64, operator string) (monitorv1.ErrorGroup, error) {
	if err := checkID(id, operator); err != nil {
		return monitorv1.ErrorGroup{}, err
	}
	return ask[monitorv1.ErrorRef, monitorv1.ErrorGroup](ctx, c, monitorv1.SubjErrorResolve,
		monitorv1.ErrorRef{Caller: c.monitorCaller(), ID: id, Operator: operator})
}

func (c *Client) MonitorBot(ctx context.Context, instance string) (monitorv1.Bot, error) {
	if !monitorNameRe.MatchString(instance) {
		return monitorv1.Bot{}, errBadMonitor
	}
	return ask[monitorv1.BotRef, monitorv1.Bot](ctx, c, monitorv1.SubjBot, monitorv1.BotRef{Caller: c.monitorCaller(), Instance: instance})
}

func (c *Client) MonitorAlerts(ctx context.Context, req monitorv1.ListAlerts) (monitorv1.AlertList, error) {
	if err := checkPage(req.Limit, req.Offset); err != nil {
		return monitorv1.AlertList{}, err
	}
	req.Caller = c.monitorCaller()
	return ask[monitorv1.ListAlerts, monitorv1.AlertList](ctx, c, monitorv1.SubjAlerts, req)
}

func (c *Client) MonitorAck(ctx context.Context, id int64, operator string) (monitorv1.Alert, error) {
	if err := checkID(id, operator); err != nil {
		return monitorv1.Alert{}, err
	}
	return ask[monitorv1.AlertRef, monitorv1.Alert](ctx, c, monitorv1.SubjAlertAck,
		monitorv1.AlertRef{Caller: c.monitorCaller(), ID: id, Operator: operator})
}

func (c *Client) MonitorMute(ctx context.Context, id int64, hours int, operator string) (monitorv1.Alert, error) {
	req := monitorv1.MuteAlert{AlertRef: monitorv1.AlertRef{Caller: c.monitorCaller(), ID: id, Operator: operator}, Hours: hours}
	if err := req.Validate(); err != nil {
		return monitorv1.Alert{}, err
	}
	return ask[monitorv1.MuteAlert, monitorv1.Alert](ctx, c, monitorv1.SubjAlertMute, req)
}

func (c *Client) MonitorRecipients(ctx context.Context) (monitorv1.Recipients, error) {
	return ask[monitorv1.Request, monitorv1.Recipients](ctx, c, monitorv1.SubjRecipients, monitorv1.Request{Caller: c.monitorCaller()})
}

func (c *Client) SetMonitorRecipients(ctx context.Context, r monitorv1.Recipients, operator string) (monitorv1.Recipients, error) {
	if strings.TrimSpace(operator) == "" || len(r.Chats) > 100 || len(r.Allowed) > 100 {
		return monitorv1.Recipients{}, errBadMonitor
	}
	seen := map[int64]bool{}
	for _, id := range append(append([]int64{}, r.Chats...), r.Allowed...) {
		if id == 0 || seen[id] {
			return monitorv1.Recipients{}, errBadMonitor
		}
		seen[id] = true
	}
	for _, id := range r.Allowed {
		if id < 0 {
			return monitorv1.Recipients{}, errBadMonitor
		}
	}
	return ask[monitorv1.SetRecipients, monitorv1.Recipients](ctx, c, monitorv1.SubjRecipientsSet,
		monitorv1.SetRecipients{Caller: c.monitorCaller(), Operator: operator, Recipients: r})
}

func (c *Client) MonitorSettings(ctx context.Context) (monitorv1.Settings, error) {
	return ask[monitorv1.Request, monitorv1.Settings](ctx, c, monitorv1.SubjSettings, monitorv1.Request{Caller: c.monitorCaller()})
}

func (c *Client) SetMonitorSwitch(ctx context.Context, key string, on bool, operator string) (monitorv1.Settings, error) {
	if !monitorSwitchRe.MatchString(key) || strings.TrimSpace(operator) == "" {
		return monitorv1.Settings{}, errBadMonitor
	}
	return ask[monitorv1.SetSetting, monitorv1.Settings](ctx, c, monitorv1.SubjSettingsSet,
		monitorv1.SetSetting{Caller: c.monitorCaller(), Operator: operator, Key: key, On: on})
}

func (c *Client) MonitorForget(ctx context.Context, name, operator string) (monitorv1.Forgotten, error) {
	if !monitorNameRe.MatchString(name) || strings.HasPrefix(name, "inst:") || strings.TrimSpace(operator) == "" {
		return monitorv1.Forgotten{}, errBadMonitor
	}
	return ask[monitorv1.Forget, monitorv1.Forgotten](ctx, c, monitorv1.SubjForget,
		monitorv1.Forget{Caller: c.monitorCaller(), Operator: operator, Name: name})
}

func (c *Client) MonitorActions(ctx context.Context, limit, offset int) (monitorv1.ActionList, error) {
	if err := checkPage(limit, offset); err != nil {
		return monitorv1.ActionList{}, err
	}
	return ask[monitorv1.ListActions, monitorv1.ActionList](ctx, c, monitorv1.SubjActions,
		monitorv1.ListActions{Caller: c.monitorCaller(), Limit: limit, Offset: offset})
}

func (c *Client) InstanceNames(ctx context.Context, instances []string) ([]creatorv1.InstanceName, error) {
	if len(instances) > creatorv1.MaxNames {
		return nil, errBadMonitor
	}
	for _, in := range instances {
		if !monitorNameRe.MatchString(in) {
			return nil, errBadMonitor
		}
	}
	res, err := ask[creatorv1.NamesRequest, creatorv1.NamesReply](ctx, c, creatorv1.SubjInstanceNames,
		creatorv1.NamesRequest{Caller: c.caller, Instances: instances})
	return res.Items, err
}

func (c *Client) CheckInstance(ctx context.Context, instance string) (creatorv1.CheckReply, error) {
	if !monitorNameRe.MatchString(instance) {
		return creatorv1.CheckReply{}, errBadMonitor
	}
	return ask[creatorv1.CheckRequest, creatorv1.CheckReply](ctx, c, creatorv1.SubjInstanceCheck,
		creatorv1.CheckRequest{Caller: c.caller, Instance: instance})
}

func (c *Client) RestartInstance(ctx context.Context, instance, operator string) (creatorv1.Instance, error) {
	if !monitorNameRe.MatchString(instance) || strings.TrimSpace(operator) == "" {
		return creatorv1.Instance{}, errBadMonitor
	}
	return ask[creatorv1.RestartRequest, creatorv1.Instance](ctx, c, creatorv1.SubjInstanceRestart,
		creatorv1.RestartRequest{Caller: c.caller, Instance: instance, Operator: operator})
}

// MonitorLogin reports one panel sign-in outcome to monitord
// (LAW-MONITOR-02). The event is validated before the wire; it carries no
// credential, and an unverified identity is never attributed.
func (c *Client) MonitorLogin(ctx context.Context, e monitorv1.LoginEvent) error {
	e.Caller = c.monitorCaller()
	if err := e.Validate(); err != nil {
		return errBadMonitor
	}
	_, err := ask[monitorv1.LoginEvent, monitorv1.LoginRecorded](ctx, c, monitorv1.SubjLogin, e)
	return err
}
