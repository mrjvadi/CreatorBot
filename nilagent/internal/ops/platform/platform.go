// Package platform is what nilopsd asks the platform's services, over the
// subjects its bus role may publish and no other.
package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// ServiceID is the broker's name towards creator and monitord.
const ServiceID = "nilops"

const wait = 8 * time.Second

// Bus asks over NATS. Key is the broker's own derived service key, never the
// platform's master secret.
type Bus struct {
	Conn *natsx.Conn
	Key  string
}

func (b Bus) creator() creatorv1.Caller {
	return creatorv1.Caller{ServiceID: ServiceID, ServiceKey: b.Key}
}

func (b Bus) monitor() agentv1.Caller {
	return agentv1.Caller{ServiceID: ServiceID, ServiceKey: b.Key}
}

func ask[Req, Res any](ctx context.Context, b Bus, subject string, req Req) (Res, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	res, err := natsx.Request[Req, Res](ctx, b.Conn, subject, req)
	if err != nil {
		return res, fmt.Errorf("%s: %w", subject, err)
	}
	return res, nil
}

// user is a Telegram id as creator spells it.
func user(id int64) string { return "user:" + strconv.FormatInt(id, 10) }

// Report is creator's figures of the last seven days, today last.
func (b Bus) Report(ctx context.Context) (creatorv1.Reports, error) {
	return ask[creatorv1.ReportsRequest, creatorv1.Reports](ctx, b, creatorv1.SubjAdminReports,
		creatorv1.ReportsRequest{Caller: b.creator(), Days: 7})
}

// Stats is the platform's totals now.
func (b Bus) Stats(ctx context.Context) (creatorv1.Stats, error) {
	return ask[creatorv1.AdminRequest, creatorv1.Stats](ctx, b, creatorv1.SubjAdminStats, creatorv1.AdminRequest{Caller: b.creator()})
}

// User is one person and their bots.
func (b Bus) User(ctx context.Context, id int64) (creatorv1.AdminUserDetail, error) {
	return ask[creatorv1.AdminUserRequest, creatorv1.AdminUserDetail](ctx, b, creatorv1.SubjAdminUser,
		creatorv1.AdminUserRequest{Caller: b.creator(), User: user(id)})
}

// Newest is a page of all bots, newest first.
func (b Bus) Newest(ctx context.Context, limit, offset int) (creatorv1.InstanceList, error) {
	return ask[creatorv1.Page, creatorv1.InstanceList](ctx, b, creatorv1.SubjAdminInstances,
		creatorv1.Page{Caller: b.creator(), Limit: limit, Offset: offset})
}

// Find is one bot by its username.
func (b Bus) Find(ctx context.Context, username string) (creatorv1.Instance, error) {
	return ask[creatorv1.FindRequest, creatorv1.Instance](ctx, b, creatorv1.SubjInstanceFind,
		creatorv1.FindRequest{Caller: b.creator(), Username: username})
}

// Restart stops and starts one bot's container, for owner.
func (b Bus) Restart(ctx context.Context, instance string, owner int64) error {
	_, err := ask[creatorv1.RestartRequest, creatorv1.Instance](ctx, b, creatorv1.SubjInstanceRestart,
		creatorv1.RestartRequest{Caller: b.creator(), Instance: instance, Operator: user(owner)})
	return err
}

// Audit adds "by Nil, for owner" to the audit log the panel shows.
func (b Bus) Audit(ctx context.Context, action, target string, owner int64, done bool) error {
	after, err := json.Marshal(map[string]any{"by": "Nil", "for": user(owner), "done": done})
	if err != nil {
		return err
	}
	_, err = ask[creatorv1.PanelAuditAddRequest, creatorv1.PanelAccess](ctx, b, creatorv1.SubjAdminPanelAuditAdd,
		creatorv1.PanelAuditAddRequest{Caller: b.creator(), Entry: creatorv1.PanelAuditEntry{
			Actor: user(owner), Action: action, Target: target, After: after,
		}})
	return err
}

// Overview is monitord's live state.
func (b Bus) Overview(ctx context.Context) (monitorv1.Overview, error) {
	return ask[monitorv1.Request, monitorv1.Overview](ctx, b, monitorv1.SubjOverview, monitorv1.Request{Caller: b.monitor()})
}

// Errors is the latest open error groups.
func (b Bus) Errors(ctx context.Context, limit int) (monitorv1.ErrorList, error) {
	return ask[monitorv1.ListErrors, monitorv1.ErrorList](ctx, b, monitorv1.SubjErrors,
		monitorv1.ListErrors{Caller: b.monitor(), Limit: limit})
}
