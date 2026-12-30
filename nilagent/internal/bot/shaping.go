package bot

import (
	"slices"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/agent"
	"github.com/mrjvadi/nilagent/internal/requests"
	"github.com/mrjvadi/nilagent/internal/shape"
	"github.com/mrjvadi/nilagent/internal/wish"
)

// shaped takes the marks out of the model's words and keeps the visible part
// short; what the model said about keeping the answer is returned.
func shaped(v visit, r request, res *agent.Result) *shape.Keep {
	a := shape.Split(res.Text)
	long := r.standing.Effect().Length == "long" || lengthFor(v) == "long" || longAsked(r.text)
	switch {
	case !v.set.Features.MoreButton:
		a.Text, a.More = strings.TrimSpace(a.Text+"\n\n"+a.More), ""
	case !long:
		a = a.Limit()
	}
	res.Text, res.More = a.Text, a.More
	// An answer that is not known yet leads nowhere.
	if a.Keep != nil && (a.Keep.Known == nil || *a.Keep.Known) {
		res.Next = a.Keep.Next
	}
	return a.Keep
}

// keeping reports a tool that stores something a person asked for, other than
// keep_request.
func keeping(tool string) bool {
	switch tool {
	case "forget_request", "set_reminder", "cancel_reminder", "remember", "forget":
		return true
	}
	return false
}

// honest replaces a promise to remember with the truth, when a lasting wish was
// written and nothing was kept of it.
func honest(v visit, r request, res *agent.Result, now time.Time) {
	timed := wish.Timed(r.text, now)
	if !r.own || !timed && !requests.Promised(r.text) || len(res.Out.Kept) > 0 || res.Pending != nil {
		return
	}
	// A tool that stores ran; keep_request alone says by Kept whether it did.
	if slices.ContainsFunc(res.Tools, keeping) {
		return
	}
	if timed {
		// Nothing will come at that time, whatever the model said of it.
		res.Text, res.More, res.Next = v.words.T("wish.notkept"), "", nil
		return
	}
	said := v.words.T("requests.notkept", lang.V{})
	// A short answer is only the promise; a long one holds something else too.
	if len([]rune(res.Text)) > 120 {
		said = res.Text + "\n\n" + said
	}
	res.Text, res.More, res.Next = said, "", nil
}
