package api

import (
	"context"
	"errors"
	"regexp"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/store"
)

var serviceName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,63}$`)

func (a *API) forget(ctx context.Context, r monitorv1.Forget) (monitorv1.Forgotten, error) {
	if r.Operator == "" || !serviceName.MatchString(r.Name) {
		return monitorv1.Forgotten{}, invalid("an operator and a service name are required")
	}
	err := a.Store.Forget(ctx, r.Name, a.Now())
	if errors.Is(err, store.ErrStillThere) {
		return monitorv1.Forgotten{}, errorsv1.New(errorsv1.CodeFailedPrecondition, "the service is still there")
	}
	if err != nil {
		return monitorv1.Forgotten{}, err
	}
	a.Log.Info("service forgotten", "by", r.Operator, "name", r.Name)
	return monitorv1.Forgotten{Name: r.Name}, nil
}

func (a *API) actions(ctx context.Context, r monitorv1.ListActions) (monitorv1.ActionList, error) {
	limit, offset := page(r.Limit, r.Offset)
	// One more than asked tells whether there is an older page.
	found, err := a.Store.Actions(ctx, limit+1, offset)
	if err != nil {
		return monitorv1.ActionList{}, err
	}
	out := monitorv1.ActionList{Items: []monitorv1.Action{}, More: len(found) > limit}
	for _, x := range found[:min(limit, len(found))] {
		out.Items = append(out.Items, monitorv1.Action{
			At: x.At, UserID: x.UserID, User: x.UserName, Action: x.Action, Target: x.Target, Result: x.Result,
		})
	}
	return out, nil
}
