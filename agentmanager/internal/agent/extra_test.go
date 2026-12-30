package agent

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"

	"github.com/mrjvadi/agentmanager/internal/auth"
	"github.com/mrjvadi/agentmanager/internal/runtime/fake"
)

var os_errExample = errors.New("meminfo unreadable")

func authKey(id string) string                             { return auth.ComputeServiceKey(secret, id) }
func newAuth(s string, allowed ...string) *auth.Authorizer { return auth.New(s, allowed...) }
func itoa(n int) string                                    { return strconv.Itoa(n) }

func freshRuntime(now func() time.Time) *fake.Runtime {
	rt := fake.New()
	rt.SetClock(now)
	return rt
}

func newTextLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func (r *rig) provisionWith(req agentv1.ProvisionRequest) (agentv1.ProvisionReply, error) {
	return r.a.Provision(context.Background(), req)
}
