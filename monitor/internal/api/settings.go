package api

import (
	"context"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/switches"
)

func (a *API) settings(ctx context.Context, _ monitorv1.Request) (monitorv1.Settings, error) {
	stored, err := a.Store.Switches(ctx)
	if err != nil {
		return monitorv1.Settings{}, err
	}
	return switches.Set(stored).List(), nil
}

func (a *API) setSetting(ctx context.Context, r monitorv1.SetSetting) (monitorv1.Settings, error) {
	if r.Operator == "" || !switches.Known(r.Key) {
		return monitorv1.Settings{}, invalid("an operator and a known switch are required")
	}
	if err := a.Store.SetSwitch(ctx, r.Key, r.On); err != nil {
		return monitorv1.Settings{}, err
	}
	a.Log.Info("switch changed", "by", r.Operator, "key", r.Key, "on", r.On)
	return a.settings(ctx, monitorv1.Request{})
}
