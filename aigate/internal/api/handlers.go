package api

import (
	"context"
	"errors"
	"strconv"
	"time"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

const flushTimeout = 3 * time.Second

func (s *Server) handlers() map[string]natsx.Handler {
	return map[string]natsx.Handler{
		aiv1.SubjStatus:            typed(s, s.Chat.Status),
		aiv1.SubjOwnerStatus:       typed(s, s.Chat.OwnerStatus),
		aiv1.SubjOwnerSet:          typed(s, s.Chat.OwnerSet),
		aiv1.SubjAdminModels:       typed(s, s.models),
		aiv1.SubjAdminModelSave:    typed(s, s.modelSave),
		aiv1.SubjAdminSettings:     typed(s, s.settings),
		aiv1.SubjAdminSettingsSave: typed(s, s.settingsSave),
		aiv1.SubjAdminUsage:        typed(s, s.usage),
	}
}

type validator interface{ Validate() error }

// typed turns a handler over typed request and reply into a transport one.
func typed[Req validator, Res any](s *Server, fn func(context.Context, Req) (Res, error)) natsx.Handler {
	return func(ctx context.Context, body []byte) (out any, _ error) {
		defer func() {
			if r := recover(); r != nil {
				s.Log.Error("handler panic")
				out = errorsv1.Fail[Res](errorsv1.New(errorsv1.CodeInternal, "internal error"))
			}
		}()
		req, err := natsx.Decode[Req](body)
		if err != nil {
			return errorsv1.Fail[Res](errorsv1.New(errorsv1.CodeInvalidArgument, "malformed request")), nil
		}
		if err := req.Validate(); err != nil {
			return errorsv1.Fail[Res](errorsv1.New(errorsv1.CodeInvalidArgument, err.Error())), nil
		}
		res, err := fn(ctx, req)
		if err != nil {
			return errorsv1.Fail[Res](s.fail(err)), nil
		}
		return errorsv1.Ok(res), nil
	}
}

// fail passes on a refusal as it is and hides everything else.
func (s *Server) fail(err error) *errorsv1.Error {
	var e *errorsv1.Error
	if errors.As(err, &e) {
		return e
	}
	s.Log.Error("request failed", "err", err)
	return errorsv1.New(errorsv1.CodeInternal, "internal error")
}

func operator(a aiv1.Admin) string { return "operator:" + strconv.FormatInt(a.Actor, 10) }

func (s *Server) models(ctx context.Context, _ aiv1.ModelsRequest) (aiv1.ModelsReply, error) {
	m, err := s.Admin.Models(ctx)
	return aiv1.ModelsReply{Models: m}, err
}

func (s *Server) modelSave(ctx context.Context, r aiv1.ModelSaveRequest) (aiv1.ModelsReply, error) {
	for _, name := range []string{r.Model.Upstream, r.Model.FallbackUpstream} {
		if name != "" && !s.Knows(name) {
			return aiv1.ModelsReply{}, errorsv1.New(errorsv1.CodeInvalidArgument, "that upstream is not configured").
				WithReason("unknown_upstream")
		}
	}
	if err := s.Admin.SaveModel(ctx, r.Model, operator(r.Admin)); err != nil {
		return aiv1.ModelsReply{}, err
	}
	return s.models(ctx, aiv1.ModelsRequest{Admin: r.Admin})
}

func (s *Server) settings(ctx context.Context, _ aiv1.SettingsRequest) (aiv1.SettingsReply, error) {
	v, err := s.Admin.Settings(ctx)
	return aiv1.SettingsReply{Settings: v}, err
}

func (s *Server) settingsSave(ctx context.Context, r aiv1.SettingsSaveRequest) (aiv1.SettingsReply, error) {
	if err := s.Admin.SaveSettings(ctx, r.Settings, r.NewRate, operator(r.Admin), s.Now()); err != nil {
		return aiv1.SettingsReply{}, err
	}
	return s.settings(ctx, aiv1.SettingsRequest{Admin: r.Admin})
}

func (s *Server) usage(ctx context.Context, r aiv1.UsageRequest) (aiv1.UsageReply, error) {
	since := s.Now().AddDate(0, 0, 1-r.Days)
	var (
		out aiv1.UsageReply
		err error
	)
	if out.Customers, err = s.Admin.Customers(ctx, since, r.Limit); err != nil {
		return out, err
	}
	if out.LostCalls, out.LostNanoUSD, err = s.Admin.Lost(ctx, since); err != nil {
		return out, err
	}
	out.Mismatches, err = s.Admin.Mismatches(ctx)
	return out, err
}
