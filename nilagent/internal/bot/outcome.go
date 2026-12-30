package bot

import (
	"context"
	"errors"
	"slices"

	"github.com/mrjvadi/nilagent/internal/agent"
	"github.com/mrjvadi/nilagent/internal/llm"
	"github.com/mrjvadi/nilagent/internal/tools"
)

// confirmable are the buttons shown here: in a group only those for a file and
// for a standing request, since the rest is the person's own.
func confirmable(v visit, list []tools.Action) []tools.Action {
	if v.private {
		return list
	}
	return slices.DeleteFunc(slices.Clone(list), func(a tools.Action) bool { return a.Kind != "fetch" && a.Kind != "request" && a.Kind != "unrequest" })
}

func moves(jobs []tools.Job) []move {
	out := make([]move, len(jobs))
	for i, j := range jobs {
		out[i] = move{Job: j}
	}
	return out
}

// class is what a failure is recorded as: never a message, which may quote the
// talk.
func class(err error) string {
	var model *llm.Error
	switch {
	case errors.As(err, &model):
		return "model_" + model.Class
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, agent.ErrEmpty):
		return "empty"
	case errors.Is(err, context.Canceled):
		return "shutdown"
	}
	return "internal"
}

func failure(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "run.timeout"
	case errors.Is(err, agent.ErrEmpty):
		return "run.empty"
	}
	return "run.failed"
}
