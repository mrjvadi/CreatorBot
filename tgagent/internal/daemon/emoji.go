package daemon

import (
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"

	"github.com/mrjvadi/tgagent/internal/vault"
)

// emojiSearch narrows the emoji search caller to its own tools and, when it
// named no account, picks the first logged-in one whose policy lists it.
func (d *Daemon) emojiSearch(req tgagentv1.CallRequest) (tgagentv1.CallRequest, *errorsv1.Error) {
	denied := fail(errorsv1.CodePermissionDenied, tgagentv1.ReasonCallerNotAllowed, "caller not allowed for this")
	if !tgagentv1.EmojiSearchTool(req.Tool) {
		return req, denied
	}
	if req.Account != "" {
		return req, nil
	}
	names, err := d.cfg.Store.List()
	if err != nil {
		return req, fail(errorsv1.CodeInternal, "internal", "internal error")
	}
	for _, name := range names {
		h, err := d.cfg.Store.Home(name)
		if err != nil || !vault.Exists(h) {
			continue
		}
		if res, err := d.effective(h); err == nil && res.Policy.AllowCaller(req.Caller.ServiceID) {
			req.Account = name
			return req, nil
		}
	}
	return req, denied
}
