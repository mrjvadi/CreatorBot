package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/tgagent/internal/accounts"
	"github.com/mrjvadi/tgagent/internal/connect"
	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/login"
	"github.com/mrjvadi/tgagent/internal/policy"
	"github.com/mrjvadi/tgagent/internal/tags"
	"github.com/mrjvadi/tgagent/internal/vault"
)

// typed turns a typed handler into a transport handler. Failures are answered
// as values (never returned as Go errors, which natsx would log and flatten);
// a panic becomes a generic internal error without the request body.
func typed[Req any, Res any](d *Daemon, fn func(context.Context, Req) (Res, *errorsv1.Error)) natsx.Handler {
	return func(ctx context.Context, body []byte) (out any, _ error) {
		defer func() {
			if r := recover(); r != nil {
				d.cfg.Log.Error("handler panic")
				out = errorsv1.Fail[Res](errorsv1.New(errorsv1.CodeInternal, "internal error"))
			}
		}()
		req, err := natsx.Decode[Req](body)
		if err != nil {
			return errorsv1.Fail[Res](errorsv1.New(errorsv1.CodeInvalidArgument, "malformed request").WithReason(tgagentv1.ReasonInvalidInput)), nil
		}
		res, e := fn(ctx, req)
		if e != nil {
			return errorsv1.Fail[Res](e), nil
		}
		return errorsv1.Ok(res), nil
	}
}

// Handlers returns subject → handler for every subject of the contract.
func (d *Daemon) Handlers() map[string]natsx.Handler {
	return map[string]natsx.Handler{
		tgagentv1.SubjCall:               typed(d, d.call),
		tgagentv1.SubjAdminAccounts:      typed(d, d.adminAccounts),
		tgagentv1.SubjAdminAccount:       typed(d, d.adminAccount),
		tgagentv1.SubjAdminRemove:        typed(d, d.adminRemove),
		tgagentv1.SubjAdminPolicyGet:     typed(d, d.adminPolicyGet),
		tgagentv1.SubjAdminPolicySet:     typed(d, d.adminPolicySet),
		tgagentv1.SubjAdminAudit:         typed(d, d.adminAuditPage),
		tgagentv1.SubjAdminTest:          typed(d, d.adminTest),
		tgagentv1.SubjAdminLoginStart:    typed(d, d.loginStart),
		tgagentv1.SubjAdminLoginPhone:    typed(d, d.loginPhone),
		tgagentv1.SubjAdminLoginCode:     typed(d, d.loginCode),
		tgagentv1.SubjAdminLoginPassword: typed(d, d.loginPassword),
		tgagentv1.SubjAdminLoginQR:       typed(d, d.loginQR),
		tgagentv1.SubjAdminLoginCancel:   typed(d, d.loginCancel),
		tgagentv1.SubjAdminTags:          typed(d, d.adminTags),
		tgagentv1.SubjAdminTagSave:       typed(d, d.adminTagSave),
		tgagentv1.SubjAdminTagDelete:     typed(d, d.adminTagDelete),
		tgagentv1.SubjAdminAccountTags:   typed(d, d.adminAccountTags),
		tgagentv1.SubjAdminJoinRetry:     typed(d, d.adminJoinRetry),
	}
}

// ── accounts ───────────────────────────────────────────────────────────────

func rfc(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

func (d *Daemon) summary(name string) tgagentv1.AccountSummary {
	h, _ := d.cfg.Store.Home(name)
	cfg, _ := accounts.LoadConfig(h)
	st := accounts.LoadState(h)
	s := tgagentv1.AccountSummary{Name: name, Display: cfg.Display, Username: cfg.Username,
		LoggedIn: vault.Exists(h), Connected: d.Connected(name), ProxySet: cfg.Proxy != "",
		LastUsed: rfc(st.LastUsed), Callers: []string{}}
	if st.FloodUntil.After(d.cfg.Now()) {
		s.FloodUntil = rfc(st.FloodUntil)
	}
	if d.cfg.Logins != nil && d.cfg.Logins.Active(name) {
		s.LoginInProgress = true
	}
	if p, err := policy.Load(h); err == nil && p.Callers != nil {
		s.Callers = p.Callers
	}
	if len(cfg.Tags) > 0 {
		if tf, err := tags.Load(d.cfg.Store.Root); err == nil {
			s.Tags = tagRefs(tf, cfg.Tags)
		}
	}
	return s
}

func (d *Daemon) adminAccounts(ctx context.Context, r tgagentv1.AccountsRequest) (tgagentv1.AccountsReply, *errorsv1.Error) {
	if e := d.authAdmin(ctx, r.Admin); e != nil {
		return tgagentv1.AccountsReply{}, e
	}
	names, err := d.cfg.Store.List()
	if err != nil {
		return tgagentv1.AccountsReply{}, fail(errorsv1.CodeInternal, "internal", "internal error")
	}
	out := tgagentv1.AccountsReply{Accounts: []tgagentv1.AccountSummary{}}
	for _, n := range names {
		out.Accounts = append(out.Accounts, d.summary(n))
	}
	return out, nil
}

func (d *Daemon) existing(name string) (home.Home, *errorsv1.Error) {
	h, err := d.cfg.Store.Home(name)
	if err != nil || !d.cfg.Store.Exists(name) {
		return h, fail(errorsv1.CodeNotFound, tgagentv1.ReasonAccountNotFound, "account not found")
	}
	return h, nil
}

func (d *Daemon) adminAccount(ctx context.Context, r tgagentv1.AccountRequest) (tgagentv1.AccountReply, *errorsv1.Error) {
	if e := d.authAdmin(ctx, r.Admin); e != nil {
		return tgagentv1.AccountReply{}, e
	}
	if r.Validate() != nil {
		return tgagentv1.AccountReply{}, invalid(nil)
	}
	h, e := d.existing(r.Name)
	if e != nil {
		return tgagentv1.AccountReply{}, e
	}
	cfg, _ := accounts.LoadConfig(h)
	return tgagentv1.AccountReply{Account: d.summary(r.Name), Proxy: accounts.MaskProxy(cfg.Proxy)}, nil
}

func (d *Daemon) adminTest(ctx context.Context, r tgagentv1.AccountRequest) (tgagentv1.TestReply, *errorsv1.Error) {
	if e := d.authAdmin(ctx, r.Admin); e != nil {
		return tgagentv1.TestReply{}, e
	}
	if r.Validate() != nil {
		return tgagentv1.TestReply{}, invalid(nil)
	}
	h, e := d.existing(r.Name)
	if e != nil {
		return tgagentv1.TestReply{}, e
	}
	if !vault.Exists(h) {
		return tgagentv1.TestReply{}, fail(errorsv1.CodeFailedPrecondition, tgagentv1.ReasonNotLoggedIn, "account is not logged in")
	}
	start := d.cfg.Now()
	a, e := d.acquire(ctx, r.Name)
	if e != nil {
		d.adminAudit(h, "admin:account_test", r.Actor, "error")
		return tgagentv1.TestReply{}, e
	}
	defer d.release(a)
	out, terr := a.conn.Agent.Call(ctx, "get_me", nil)
	if terr != nil {
		return tgagentv1.TestReply{}, mapToolErr(terr)
	}
	d.adminAudit(h, "admin:account_test", r.Actor, "ok")
	rep := tgagentv1.TestReply{OK: true, DurationMS: d.cfg.Now().Sub(start).Milliseconds()}
	if m, ok := out.(map[string]any); ok {
		if me, ok := m["me"].(interface{}); ok {
			raw, _ := json.Marshal(me)
			var self struct {
				ID        int64  `json:"id"`
				Username  string `json:"username"`
				FirstName string `json:"first_name"`
				LastName  string `json:"last_name"`
			}
			_ = json.Unmarshal(raw, &self)
			rep.UserID, rep.Username, rep.Name = self.ID, self.Username, strings.TrimSpace(self.FirstName+" "+self.LastName)
		}
	}
	return rep, nil
}

func (d *Daemon) adminRemove(ctx context.Context, r tgagentv1.RemoveRequest) (tgagentv1.RemoveReply, *errorsv1.Error) {
	if e := d.authAdmin(ctx, r.Admin); e != nil {
		return tgagentv1.RemoveReply{}, e
	}
	if r.Validate() != nil {
		return tgagentv1.RemoveReply{}, invalid(nil)
	}
	h, e := d.existing(r.Name)
	if e != nil {
		return tgagentv1.RemoveReply{}, e
	}
	if d.cfg.Logins != nil && d.cfg.Logins.Active(r.Name) {
		return tgagentv1.RemoveReply{}, fail(errorsv1.CodeConflict, tgagentv1.ReasonInUse, "a login is in progress for this account")
	}
	// Refuse while a call is in flight; block new ones for the duration.
	d.mu.Lock()
	a := d.accts[r.Name]
	if a == nil {
		a = &acct{}
		d.accts[r.Name] = a
	}
	if a.inflight > 0 || a.removing {
		d.mu.Unlock()
		return tgagentv1.RemoveReply{}, fail(errorsv1.CodeConflict, tgagentv1.ReasonInUse, "a call is in flight; retry shortly")
	}
	a.removing = true
	d.mu.Unlock()
	undo := func() {
		d.mu.Lock()
		a.removing = false
		d.mu.Unlock()
	}

	a.cmu.Lock()
	defer a.cmu.Unlock()
	if a.conn == nil {
		lock, err := h.Lock()
		if err != nil {
			undo()
			return tgagentv1.RemoveReply{}, fail(errorsv1.CodeConflict, tgagentv1.ReasonAccountBusy, "the account is in use by another process")
		}
		a.lock = lock
	}
	if vault.Exists(h) && !r.LocalOnly {
		lctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		conn := a.conn
		if conn == nil {
			c, err := d.cfg.Connector(lctx, r.Name, h)
			if err != nil {
				a.lock.Close()
				a.lock = nil
				undo()
				return tgagentv1.RemoveReply{}, fail(errorsv1.CodeUnavailable, tgagentv1.ReasonLogoutFailed, "could not reach Telegram to log out; retry or remove with local_only")
			}
			conn = c
		}
		err := conn.LogOut(lctx)
		if a.conn == nil {
			conn.Close()
		}
		if err != nil {
			if a.conn == nil {
				a.lock.Close()
				a.lock = nil
			}
			undo()
			return tgagentv1.RemoveReply{}, fail(errorsv1.CodeUnavailable, tgagentv1.ReasonLogoutFailed, "auth.logOut failed; retry or remove with local_only")
		}
	}
	if a.conn != nil {
		a.conn.Close()
		a.conn = nil
	}
	if a.lock != nil {
		a.lock.Close()
		a.lock = nil
	}
	if err := d.cfg.Store.Remove(r.Name); err != nil {
		undo()
		return tgagentv1.RemoveReply{}, fail(errorsv1.CodeInternal, "internal", "could not delete the account directory")
	}
	d.mu.Lock()
	delete(d.accts, r.Name)
	d.mu.Unlock()
	d.adminAudit(d.cfg.Store.Root, "admin:account_removed", r.Actor, "ok")
	d.joiner.Reconcile(r.Actor) // its queued joins are cancelled
	d.cfg.Log.Info("account removed", "account", r.Name, "actor", r.Actor)
	return tgagentv1.RemoveReply{Removed: true}, nil
}

// ── policy ─────────────────────────────────────────────────────────────────

func toContractPolicy(p policy.Policy) tgagentv1.Policy {
	allow := []string{"me"}
	if p.WriteAllow != nil {
		allow = *p.WriteAllow
	}
	callers := p.Callers
	if callers == nil {
		callers = []string{}
	}
	return tgagentv1.Policy{WriteAllow: allow, Callers: callers, MaxNewRecipientsPerDay: p.MaxRecipients(), FloodWaitCapSeconds: p.FloodCapSeconds()}
}

func (d *Daemon) adminPolicyGet(ctx context.Context, r tgagentv1.AccountRequest) (tgagentv1.PolicyGetReply, *errorsv1.Error) {
	if e := d.authAdmin(ctx, r.Admin); e != nil {
		return tgagentv1.PolicyGetReply{}, e
	}
	if r.Validate() != nil {
		return tgagentv1.PolicyGetReply{}, invalid(nil)
	}
	h, e := d.existing(r.Name)
	if e != nil {
		return tgagentv1.PolicyGetReply{}, e
	}
	p, err := policy.Load(h)
	if err != nil {
		return tgagentv1.PolicyGetReply{}, fail(errorsv1.CodeFailedPrecondition, tgagentv1.ReasonInvalidInput, "policy file is invalid; set it again")
	}
	_, statErr := os.Stat(h.Path(policy.FileName))
	rep := tgagentv1.PolicyGetReply{Policy: toContractPolicy(p), IsDefault: statErr != nil}
	// Policy stays the account's own; the effective one and where each part
	// comes from are extra, and only present when the account has tags.
	if cfg, cerr := accounts.LoadConfig(h); cerr == nil && len(cfg.Tags) > 0 {
		if tf, terr := tags.Load(d.cfg.Store.Root); terr == nil {
			if refs := tagRefs(tf, cfg.Tags); len(refs) > 0 {
				if res, eerr := d.effective(h); eerr == nil {
					eff := toContractPolicy(res.Policy)
					rep.Effective = &eff
					rep.Tags = refs
					rep.Sources = &tgagentv1.PolicySources{WriteAllow: res.Sources.WriteAllow, Callers: res.Sources.Callers,
						MaxNewRecipientsPerDay: res.Sources.MaxNew, FloodWaitCapSeconds: res.Sources.FloodCap}
				}
			}
		}
	}
	return rep, nil
}

func (d *Daemon) adminPolicySet(ctx context.Context, r tgagentv1.PolicySetRequest) (tgagentv1.PolicyGetReply, *errorsv1.Error) {
	if e := d.authAdmin(ctx, r.Admin); e != nil {
		return tgagentv1.PolicyGetReply{}, e
	}
	if r.Validate() != nil {
		return tgagentv1.PolicyGetReply{}, invalid(nil)
	}
	h, e := d.existing(r.Name)
	if e != nil {
		return tgagentv1.PolicyGetReply{}, e
	}
	old, err := policy.Load(h)
	if err != nil {
		old = policy.Policy{}
	}
	seen := map[string]bool{}
	allow := []string{}
	for _, x := range r.Policy.WriteAllow {
		x = strings.TrimSpace(x)
		if x == "" || seen[strings.ToLower(x)] {
			continue
		}
		seen[strings.ToLower(x)] = true
		allow = append(allow, x)
	}
	callers := []string{}
	seenC := map[string]bool{}
	for _, c := range r.Policy.Callers {
		if !seenC[c] {
			seenC[c] = true
			callers = append(callers, c)
		}
	}
	np := policy.Policy{WriteAllow: &allow, Callers: callers, MaxNewRecipientsPerDay: r.Policy.MaxNewRecipientsPerDay,
		FloodWaitCapSeconds: r.Policy.FloodWaitCapSeconds, SendFileDirs: old.SendFileDirs}
	if err := np.Validate(); err != nil {
		return tgagentv1.PolicyGetReply{}, fail(errorsv1.CodeInvalidArgument, tgagentv1.ReasonInvalidInput, err.Error())
	}
	if err := policy.Save(h, np); err != nil {
		return tgagentv1.PolicyGetReply{}, fail(errorsv1.CodeInternal, "internal", "could not save the policy")
	}
	d.adminAudit(h, "admin:policy_set", r.Actor, "ok")
	return tgagentv1.PolicyGetReply{Policy: toContractPolicy(np)}, nil
}

// ── audit ──────────────────────────────────────────────────────────────────

func (d *Daemon) adminAuditPage(ctx context.Context, r tgagentv1.AuditRequest) (tgagentv1.AuditReply, *errorsv1.Error) {
	if e := d.authAdmin(ctx, r.Admin); e != nil {
		return tgagentv1.AuditReply{}, e
	}
	if r.Validate() != nil {
		return tgagentv1.AuditReply{}, invalid(nil)
	}
	h, e := d.existing(r.Name)
	if e != nil {
		return tgagentv1.AuditReply{}, e
	}
	limit := r.Limit
	if limit == 0 {
		limit = 100
	}
	if limit > 200 {
		limit = 200
	}
	all := readAudit(h.Path("audit.log"))
	rep := tgagentv1.AuditReply{Entries: []tgagentv1.AuditEntry{}}
	if r.Offset >= len(all) {
		return rep, nil
	}
	end := r.Offset + limit
	if end > len(all) {
		end = len(all)
	}
	rep.Entries = all[r.Offset:end]
	if end < len(all) {
		rep.NextOffset = end
	}
	return rep, nil
}

// readAudit returns the audit log newest first (last 2 MiB at most).
func readAudit(path string) []tgagentv1.AuditEntry {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > 1<<21 {
		_, _ = f.Seek(st.Size()-(1<<21), 0)
	}
	var out []tgagentv1.AuditEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var e struct {
			Time       time.Time `json:"time"`
			Tool       string    `json:"tool"`
			Peer       string    `json:"peer"`
			MessageID  int       `json:"message_id"`
			Caller     string    `json:"caller"`
			Actor      int64     `json:"actor"`
			Outcome    string    `json:"outcome"`
			DurationMS int64     `json:"duration_ms"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		out = append(out, tgagentv1.AuditEntry{Time: e.Time.UTC().Format(time.RFC3339), Tool: e.Tool, Peer: e.Peer,
			MessageID: e.MessageID, Caller: e.Caller, Actor: e.Actor, Outcome: e.Outcome, DurationMS: e.DurationMS})
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// ── login ──────────────────────────────────────────────────────────────────

func loginErr(err error) *errorsv1.Error {
	var se *login.StepError
	if !errors.As(err, &se) {
		return fail(errorsv1.CodeInternal, "internal", "internal error")
	}
	code := errorsv1.CodeFailedPrecondition
	reason := se.Code
	switch se.Code {
	case "busy":
		code, reason = errorsv1.CodeConflict, tgagentv1.ReasonFlowBusy
	case "exists":
		code, reason = errorsv1.CodeConflict, tgagentv1.ReasonExists
	case "wrong_step":
		code, reason = errorsv1.CodeConflict, tgagentv1.ReasonWrongStep
	case "no_flow":
		code, reason = errorsv1.CodeNotFound, tgagentv1.ReasonNoFlow
	case "invalid_input":
		code, reason = errorsv1.CodeInvalidArgument, tgagentv1.ReasonInvalidInput
	case "network", "timeout", "telegram_error":
		code = errorsv1.CodeUnavailable
	}
	e := errorsv1.New(code, se.Message).WithReason(reason)
	if se.RetryAfter > 0 {
		e = e.WithDetail(tgagentv1.DetailRetryAfter, itoa(se.RetryAfter))
	}
	return e
}

func reply(flowID string, st login.Status) tgagentv1.LoginReply {
	r := tgagentv1.LoginReply{FlowID: flowID, Name: st.Name, Step: st.Step, QRURL: st.QRURL, Display: st.Display}
	if st.Error != nil {
		r.Error = &tgagentv1.StepError{Reason: st.Error.Code, Message: st.Error.Message, RetryAfterSeconds: st.Error.RetryAfter, Fatal: st.Error.Fatal}
	}
	return r
}

func (d *Daemon) flowName(id string) (string, *errorsv1.Error) {
	d.fmu.Lock()
	defer d.fmu.Unlock()
	n, ok := d.flows[id]
	if !ok {
		return "", fail(errorsv1.CodeNotFound, tgagentv1.ReasonNoFlow, "login flow not found or expired")
	}
	return n, nil
}

func (d *Daemon) loginStart(ctx context.Context, r tgagentv1.LoginStartRequest) (tgagentv1.LoginReply, *errorsv1.Error) {
	if e := d.authAdmin(ctx, r.Admin); e != nil {
		return tgagentv1.LoginReply{}, e
	}
	if r.Validate() != nil {
		return tgagentv1.LoginReply{}, invalid(nil)
	}
	if r.Proxy != "" {
		if _, err := connect.DialerFromProxy(r.Proxy); err != nil {
			return tgagentv1.LoginReply{}, fail(errorsv1.CodeInvalidArgument, tgagentv1.ReasonInvalidInput, "proxy must look like socks5://host:port")
		}
	}
	if len(r.Tags) > 0 {
		tf, terr := tags.Load(d.cfg.Store.Root)
		if terr != nil {
			return tgagentv1.LoginReply{}, tagsUnreadable()
		}
		for _, id := range r.Tags {
			if tf.Find(id) < 0 {
				return tgagentv1.LoginReply{}, fail(errorsv1.CodeInvalidArgument, tgagentv1.ReasonTagNotFound, "a tag does not exist")
			}
		}
	}
	st, err := d.cfg.Logins.Start(ctx, login.Params{Name: r.Name, APIID: r.APIID, APIHash: r.APIHash, Proxy: r.Proxy, Actor: r.Actor, Tags: r.Tags})
	if err != nil {
		return tgagentv1.LoginReply{}, loginErr(err)
	}
	id := randomID()
	d.fmu.Lock()
	d.flows[id] = r.Name
	d.fmu.Unlock()
	if r.Method == tgagentv1.LoginMethodQR {
		st, err = d.cfg.Logins.StartQR(ctx, r.Name)
		if err != nil {
			d.cfg.Logins.Cancel(r.Name)
			return tgagentv1.LoginReply{}, loginErr(err)
		}
	}
	d.adminAudit(d.cfg.Store.Root, "admin:login_start", r.Actor, "ok")
	return reply(id, st), nil
}

func (d *Daemon) step(a tgagentv1.Admin, flowID string, do func(name string) (login.Status, error)) (tgagentv1.LoginReply, *errorsv1.Error) {
	if e := d.authAdmin(ctx, a); e != nil {
		return tgagentv1.LoginReply{}, e
	}
	name, e := d.flowName(flowID)
	if e != nil {
		return tgagentv1.LoginReply{}, e
	}
	st, err := do(name)
	if err != nil {
		var se *login.StepError
		if errors.As(err, &se) && se.Code == "no_flow" {
			d.fmu.Lock()
			delete(d.flows, flowID)
			d.fmu.Unlock()
		}
		return tgagentv1.LoginReply{}, loginErr(err)
	}
	if st.Step == login.StepDone || (st.Error != nil && st.Error.Fatal) {
		d.fmu.Lock()
		delete(d.flows, flowID)
		d.fmu.Unlock()
	}
	if st.Step == login.StepDone {
		// A new account may carry tags with groups: queue its joins.
		d.joiner.Reconcile(a.Actor)
		d.joiner.Wake()
	}
	return reply(flowID, st), nil
}

func (d *Daemon) loginPhone(ctx context.Context, r tgagentv1.LoginStepRequest) (tgagentv1.LoginReply, *errorsv1.Error) {
	return d.step(r.Admin, r.FlowID, func(n string) (login.Status, error) { return d.cfg.Logins.Phone(ctx, n, r.Phone) })
}

func (d *Daemon) loginCode(ctx context.Context, r tgagentv1.LoginStepRequest) (tgagentv1.LoginReply, *errorsv1.Error) {
	return d.step(r.Admin, r.FlowID, func(n string) (login.Status, error) { return d.cfg.Logins.Code(ctx, n, r.Code) })
}

func (d *Daemon) loginPassword(ctx context.Context, r tgagentv1.LoginStepRequest) (tgagentv1.LoginReply, *errorsv1.Error) {
	return d.step(r.Admin, r.FlowID, func(n string) (login.Status, error) { return d.cfg.Logins.Password(ctx, n, r.Password) })
}

func (d *Daemon) loginQR(ctx context.Context, r tgagentv1.LoginStepRequest) (tgagentv1.LoginReply, *errorsv1.Error) {
	return d.step(r.Admin, r.FlowID, func(n string) (login.Status, error) {
		st, err := d.cfg.Logins.Status(ctx, n)
		if err != nil {
			return st, err
		}
		if st.Step == login.StepPhone {
			return d.cfg.Logins.StartQR(ctx, n)
		}
		return st, nil
	})
}

func (d *Daemon) loginCancel(ctx context.Context, r tgagentv1.LoginStepRequest) (tgagentv1.LoginReply, *errorsv1.Error) {
	if e := d.authAdmin(ctx, r.Admin); e != nil {
		return tgagentv1.LoginReply{}, e
	}
	name, e := d.flowName(r.FlowID)
	if e != nil {
		return tgagentv1.LoginReply{}, e
	}
	d.cfg.Logins.Cancel(name)
	d.fmu.Lock()
	delete(d.flows, r.FlowID)
	d.fmu.Unlock()
	return tgagentv1.LoginReply{FlowID: r.FlowID, Name: name, Step: tgagentv1.StepCancelled}, nil
}
