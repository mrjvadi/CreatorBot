package hub

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/panel/internal/console"
)

type monitorFake struct {
	*financeFake
	console.AccessAdmin
	did     []string
	named   []string
	restart error
}

func (f *monitorFake) InstanceNames(_ context.Context, ids []string) ([]creatorv1.InstanceName, error) {
	f.named = append(f.named, strings.Join(ids, " "))
	return []creatorv1.InstanceName{{Instance: "inst:p1", Username: "shop_bot", Owner: "77"}}, nil
}

func (f *monitorFake) MonitorOverview(context.Context) (monitorv1.Overview, error) {
	return monitorv1.Overview{OpenAlerts: 2, Components: []monitorv1.Component{
		{Kind: "bot", Name: "inst:p1"}, {Kind: "bot", Name: "inst:p2"}, {Kind: "service", Name: "walletd"},
	}}, nil
}
func (f *monitorFake) MonitorErrors(context.Context, monitorv1.ListErrors) (monitorv1.ErrorList, error) {
	return monitorv1.ErrorList{Items: []monitorv1.ErrorGroup{{ID: 3, Source: "inst:p1"}}}, nil
}
func (f *monitorFake) MonitorError(_ context.Context, id int64) (monitorv1.ErrorDetail, error) {
	return monitorv1.ErrorDetail{ErrorGroup: monitorv1.ErrorGroup{ID: id}}, nil
}
func (f *monitorFake) MonitorResolve(_ context.Context, id int64, by string) (monitorv1.ErrorGroup, error) {
	f.did = append(f.did, "resolve "+by)
	return monitorv1.ErrorGroup{ID: id}, nil
}
func (f *monitorFake) MonitorBot(_ context.Context, instance string) (monitorv1.Bot, error) {
	return monitorv1.Bot{Component: monitorv1.Component{Name: instance}}, nil
}
func (f *monitorFake) MonitorAlerts(context.Context, monitorv1.ListAlerts) (monitorv1.AlertList, error) {
	return monitorv1.AlertList{Items: []monitorv1.Alert{}}, nil
}
func (f *monitorFake) MonitorAck(_ context.Context, id int64, by string) (monitorv1.Alert, error) {
	f.did = append(f.did, "ack "+by)
	return monitorv1.Alert{ID: id}, nil
}
func (f *monitorFake) MonitorMute(_ context.Context, id int64, hours int, by string) (monitorv1.Alert, error) {
	f.did = append(f.did, "mute "+by)
	return monitorv1.Alert{ID: id}, nil
}
func (f *monitorFake) MonitorRecipients(context.Context) (monitorv1.Recipients, error) {
	return monitorv1.Recipients{Chats: []int64{}, Allowed: []int64{}}, nil
}
func (f *monitorFake) SetMonitorRecipients(_ context.Context, r monitorv1.Recipients, by string) (monitorv1.Recipients, error) {
	f.did = append(f.did, "recipients "+by)
	return r, nil
}
func (f *monitorFake) MonitorSettings(context.Context) (monitorv1.Settings, error) {
	return monitorv1.Settings{Switches: []monitorv1.Switch{}}, nil
}
func (f *monitorFake) SetMonitorSwitch(_ context.Context, key string, _ bool, by string) (monitorv1.Settings, error) {
	f.did = append(f.did, "switch "+key+" "+by)
	return monitorv1.Settings{Switches: []monitorv1.Switch{}}, nil
}
func (f *monitorFake) MonitorForget(_ context.Context, name, by string) (monitorv1.Forgotten, error) {
	f.did = append(f.did, "forget "+name+" "+by)
	return monitorv1.Forgotten{Name: name}, nil
}
func (f *monitorFake) MonitorActions(context.Context, int, int) (monitorv1.ActionList, error) {
	return monitorv1.ActionList{Items: []monitorv1.Action{}}, nil
}
func (f *monitorFake) CheckInstance(_ context.Context, instance string) (creatorv1.CheckReply, error) {
	f.did = append(f.did, "check "+instance)
	return creatorv1.CheckReply{Instance: instance}, nil
}
func (f *monitorFake) RestartInstance(_ context.Context, instance, by string) (creatorv1.Instance, error) {
	f.did = append(f.did, "restart "+instance+" "+by)
	return creatorv1.Instance{ID: instance, AdminURL: "http://inst:8081"}, f.restart
}

var monitorGets = []string{"overview", "errors", "errors/3", "alerts", "actions", "bots/i1", "settings", "recipients"}

func TestMonitoringIsForOperatorsAndNamesWhoActed(t *testing.T) {
	h, ff := financeHarness(t)
	access := &accessConsole{fakeConsole: &fakeConsole{}, perms: map[string][]string{}}
	f := &monitorFake{financeFake: ff, AccessAdmin: access}
	h.h.cfg.Console = f
	const base = "/api/admin/monitor/"
	customer, admin := h.login(100), h.login(900)
	for _, p := range monitorGets {
		expect(t, h.do("GET", base+p, customer, origin, ""), http.StatusForbidden)
		expect(t, h.do("GET", base+p, nil, origin, ""), http.StatusUnauthorized)
		expect(t, h.do("GET", base+p, admin, nil, ""), http.StatusOK)
	}
	posts := [][2]string{
		{"errors/3/resolve", ""}, {"alerts/3/ack", ""}, {"alerts/3/mute", `{"hours":8}`},
		{"services/walletd/forget", ""}, {"bots/i1/restart", ""}, {"switches/logs", `{"enabled":false}`},
		{"recipients", `{"chats":[1],"allowed":[2]}`},
	}
	for _, p := range posts {
		expect(t, h.do("POST", base+p[0], customer, origin, p[1]), http.StatusForbidden)
		expect(t, h.do("POST", base+p[0], admin, nil, p[1]), http.StatusForbidden) // no origin
	}
	if len(f.did) != 0 {
		t.Fatalf("a refused caller acted: %v", f.did)
	}
	f.did, access.log = nil, nil
	for _, p := range posts {
		expect(t, h.do("POST", base+p[0], admin, origin, p[1]), http.StatusOK)
	}
	want := []string{
		"resolve user:900", "ack user:900", "mute user:900", "forget walletd user:900",
		"restart i1 user:900", "switch logs user:900", "recipients user:900",
	}
	if !slices.Equal(f.did, want) {
		t.Fatalf("did %q", f.did)
	}
	// Every other action leaves the gate's line; a restart leaves creator's.
	if len(access.log) != len(posts)-1 {
		t.Fatalf("%d audit lines", len(access.log))
	}
	if body := h.do("POST", base+"bots/i1/restart", admin, origin, "").Body.String(); strings.Contains(body, "8081") {
		t.Fatalf("the admin address left the hub: %s", body)
	}
	for _, bad := range [][2]string{{"alerts/x/ack", ""}, {"alerts/3/mute", `{}`}, {"switches/logs", `{}`}} {
		expect(t, h.do("POST", base+bad[0], admin, origin, bad[1]), http.StatusBadRequest)
	}
}

func TestARestartCreatorNeverHeardLeavesOneLine(t *testing.T) {
	h, ff := financeHarness(t)
	access := &accessConsole{fakeConsole: &fakeConsole{}, perms: map[string][]string{}}
	f := &monitorFake{financeFake: ff, AccessAdmin: access}
	h.h.cfg.Console = f
	admin := h.login(900)
	const path = "/api/admin/monitor/bots/i1/restart"

	// creator refusing has written its own line.
	f.restart = errorsv1.New(errorsv1.CodeUnavailable, "the server did not take it")
	h.do("POST", path, admin, origin, "")
	if len(access.log) != 0 {
		t.Fatalf("a second line: %v", access.log)
	}
	f.restart = errorsv1.Wrap(errorsv1.CodeUnavailable, "nobody is serving", errors.New("no responders"))
	h.do("POST", path, admin, origin, "")
	if len(access.log) != 1 || access.log[0].Target != path || !strings.Contains(string(access.log[0].After), `"reached":false`) {
		t.Fatalf("log %v", access.log)
	}
}

func TestMonitoringNamesItsBotsInOneRead(t *testing.T) {
	h, ff := financeHarness(t)
	f := &monitorFake{financeFake: ff}
	h.h.cfg.Console = f
	body := h.do("GET", "/api/admin/monitor/overview", h.login(900), nil, "").Body.String()
	if !strings.Contains(body, `"names":{"inst:p1":{"username":"shop_bot","owner":"77"}}`) || !strings.Contains(body, `"open_alerts":2`) {
		t.Fatalf("overview %s", body)
	}
	if !slices.Equal(f.named, []string{"inst:p1 inst:p2"}) {
		t.Fatalf("asked %q", f.named)
	}
}

// Negative: check is operator-only with origin, invalid input is 400 in the
// hub and never reaches monitord, the error list names its bots, and a
// console without monitoring answers 501.
func TestMonitoringCheckAndValidation(t *testing.T) {
	h, ff := financeHarness(t)
	access := &accessConsole{fakeConsole: &fakeConsole{}, perms: map[string][]string{}}
	f := &monitorFake{financeFake: ff, AccessAdmin: access}
	h.h.cfg.Console = f
	const base = "/api/admin/monitor/"
	customer, admin := h.login(100), h.login(900)
	expect(t, h.do("POST", base+"bots/i1/check", customer, origin, ""), http.StatusForbidden)
	expect(t, h.do("POST", base+"bots/i1/check", nil, origin, ""), http.StatusUnauthorized)
	expect(t, h.do("POST", base+"bots/i1/check", admin, nil, ""), http.StatusForbidden)
	if len(f.did) != 0 {
		t.Fatalf("refused check acted: %v", f.did)
	}
	expect(t, h.do("POST", base+"bots/i1/check", admin, origin, ""), http.StatusOK)
	if !slices.Equal(f.did, []string{"check i1"}) {
		t.Fatalf("did %q", f.did)
	}
	f.did = nil
	for _, bad := range [][3]string{
		{"GET", "errors?status=bogus", ""}, {"GET", "errors?limit=101", ""},
		{"GET", "errors?limit=abc", ""}, {"GET", "alerts?open=true", ""},
		{"GET", "actions?offset=-1", ""}, {"GET", "bots/bad%20name", ""},
		{"POST", "alerts/3/mute", `{"hours":2}`}, {"POST", "alerts/0/ack", ""},
		{"POST", "switches/Bad%20Key", `{"enabled":true}`},
		{"POST", "recipients", `{"chats":[0],"allowed":[]}`},
		{"POST", "recipients", `{"chats":[1,1],"allowed":[]}`},
		{"POST", "recipients", `{"chats":[],"allowed":[-5]}`},
		{"POST", "services/inst:p1/forget", ""},
		{"POST", "bots/bad%20name/check", ""}, {"POST", "bots/bad%20name/restart", ""},
	} {
		expect(t, h.do(bad[0], base+bad[1], admin, origin, bad[2]), http.StatusBadRequest)
	}
	if len(f.did) != 0 {
		t.Fatalf("invalid input reached downstream: %v", f.did)
	}
	body := h.do("GET", base+"errors", admin, nil, "").Body.String()
	if !strings.Contains(body, `"names":{"inst:p1"`) {
		t.Fatalf("error list does not name its bots: %s", body)
	}
	h.h.cfg.Console = ff // no MonitorAdmin
	expect(t, h.do("GET", base+"overview", admin, nil, ""), http.StatusNotImplemented)
	expect(t, h.do("POST", base+"bots/i1/restart", admin, origin, ""), http.StatusNotImplemented)
}
