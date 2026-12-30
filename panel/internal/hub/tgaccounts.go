package hub

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// Telegram user accounts (tgagent), the owner's page.
//
// This is stricter than the other operator routes because an account here is
// a whole Telegram identity: whoever can add one, or change what it may do,
// can read and write as that person. So:
//
//   - only a session whose id is in TG_ACCOUNTS_OWNERS (and is also a
//     platform admin) reaches any route; an empty list switches the feature
//     off for everyone (501), including the nav entry;
//   - the actor written to the daemon's audit is the session's id, never a
//     field of the request;
//   - api_hash, phone, login code and 2FA password are read from the POST
//     body into a local, handed to the subject and dropped. They are never
//     logged, never in a URL or query string, never in a reply, and the hub
//     keeps no copy. (The hub does not log requests at all; keep it so.)
//   - the login steps are rate limited per session.

// isTGOwner is the one gate for the feature.
func (h *Hub) isTGOwner(id int64) bool {
	if !h.isAdmin(id) {
		return false
	}
	for _, o := range h.cfg.TGAccountOwners {
		if o == id {
			return true
		}
	}
	return false
}

// tgEnabled says whether the feature is on at all (owners listed and the
// console can reach tgagent).
func (h *Hub) tgEnabled() bool {
	if len(h.cfg.TGAccountOwners) == 0 || h.cfg.Console == nil {
		return false
	}
	_, ok := h.cfg.Console.(console.TGAccountAdmin)
	return ok
}

// mountTGAccounts registers the routes. `admin` already means: logged in,
// same-origin for writes, platform admin.
func (h *Hub) mountTGAccounts(admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	own := func(fn func(http.ResponseWriter, *http.Request, int64, console.TGAccountAdmin)) http.HandlerFunc {
		return admin(func(w http.ResponseWriter, r *http.Request, id int64) {
			if !h.tgEnabled() {
				fail(w, http.StatusNotImplemented, "telegram accounts are not available")
				return
			}
			if !h.isTGOwner(id) {
				fail(w, http.StatusForbidden, "not an owner of telegram accounts")
				return
			}
			fn(w, r, id, h.cfg.Console.(console.TGAccountAdmin))
		})
	}
	const base = "/api/admin/tg-accounts"
	h.mux.HandleFunc("GET "+base, own(h.tgList))
	h.mux.HandleFunc("GET "+base+"/{name}", own(h.tgOne))
	h.mux.HandleFunc("POST "+base+"/{name}/test", own(h.tgTest))
	h.mux.HandleFunc("POST "+base+"/{name}/remove", own(h.tgRemove))
	h.mux.HandleFunc("GET "+base+"/{name}/policy", own(h.tgPolicyGet))
	h.mux.HandleFunc("POST "+base+"/{name}/policy", own(h.tgPolicySet))
	h.mux.HandleFunc("GET "+base+"/{name}/audit", own(h.tgAudit))
	h.mux.HandleFunc("POST "+base+"/login/start", own(h.tgLoginStart))
	h.mountTGTags(admin)
	for _, s := range []string{console.TGStepPhone, console.TGStepCode, console.TGStepPassword, console.TGStepQR, console.TGStepCancel} {
		h.mux.HandleFunc("POST "+base+"/login/"+s, own(h.tgLoginStep(s)))
	}
}

func tgName(w http.ResponseWriter, r *http.Request) (string, bool) {
	n := r.PathValue("name")
	if !tgagentv1.ValidAccountName(n) {
		fail(w, http.StatusBadRequest, "bad account name")
		return "", false
	}
	return n, true
}

func (h *Hub) tgList(w http.ResponseWriter, r *http.Request, id int64, a console.TGAccountAdmin) {
	h.answer(w, func() (any, error) {
		l, err := a.TGAccounts(r.Context(), id)
		if err != nil {
			return nil, err
		}
		if l.Accounts == nil {
			l.Accounts = []tgagentv1.AccountSummary{}
		}
		for i := range l.Accounts {
			if l.Accounts[i].Callers == nil {
				l.Accounts[i].Callers = []string{}
			}
		}
		return l, nil
	})
}

func (h *Hub) tgOne(w http.ResponseWriter, r *http.Request, id int64, a console.TGAccountAdmin) {
	n, ok := tgName(w, r)
	if !ok {
		return
	}
	h.answer(w, func() (any, error) { return a.TGAccount(r.Context(), id, n) })
}

func (h *Hub) tgTest(w http.ResponseWriter, r *http.Request, id int64, a console.TGAccountAdmin) {
	n, ok := tgName(w, r)
	if !ok {
		return
	}
	h.answer(w, func() (any, error) { return a.TGTest(r.Context(), id, n) })
}

func (h *Hub) tgRemove(w http.ResponseWriter, r *http.Request, id int64, a console.TGAccountAdmin) {
	n, ok := tgName(w, r)
	if !ok {
		return
	}
	var body struct {
		Confirm   string `json:"confirm"`
		LocalOnly bool   `json:"local_only"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Confirm != n {
		failWith(w, http.StatusBadRequest, "type the account name to confirm", "invalid_argument", "confirm_mismatch")
		return
	}
	h.answer(w, func() (any, error) { return a.TGRemove(r.Context(), id, n, body.Confirm, body.LocalOnly) })
}

func (h *Hub) tgPolicyGet(w http.ResponseWriter, r *http.Request, id int64, a console.TGAccountAdmin) {
	n, ok := tgName(w, r)
	if !ok {
		return
	}
	h.answer(w, func() (any, error) { return a.TGPolicyGet(r.Context(), id, n) })
}

const (
	tgMaxEntries   = 100
	tgMaxEntryLen  = 128
	tgMaxPerDay    = 1000
	tgMaxFloodWait = 600
)

func (h *Hub) tgPolicySet(w http.ResponseWriter, r *http.Request, id int64, a console.TGAccountAdmin) {
	n, ok := tgName(w, r)
	if !ok {
		return
	}
	var p tgagentv1.Policy
	if !decode(w, r, &p) {
		return
	}
	if msg := checkPolicy(p); msg != "" {
		failWith(w, http.StatusBadRequest, msg, "invalid_argument", "bad_policy")
		return
	}
	if p.WriteAllow == nil {
		p.WriteAllow = []string{}
	}
	if p.Callers == nil {
		p.Callers = []string{}
	}
	h.answer(w, func() (any, error) { return a.TGPolicySet(r.Context(), id, n, p) })
}

// checkPolicy is the shape check; the daemon validates the entries' meaning.
func checkPolicy(p tgagentv1.Policy) string {
	if len(p.WriteAllow) > tgMaxEntries || len(p.Callers) > tgMaxEntries {
		return "too many entries"
	}
	for _, l := range [][]string{p.WriteAllow, p.Callers} {
		for _, s := range l {
			if len(s) > tgMaxEntryLen || strings.ContainsAny(s, "\r\n\t") {
				return "an entry is too long or has control characters"
			}
		}
	}
	if p.MaxNewRecipientsPerDay < 0 || p.MaxNewRecipientsPerDay > tgMaxPerDay {
		return "max_new_recipients_per_day is out of range"
	}
	if p.FloodWaitCapSeconds < 0 || p.FloodWaitCapSeconds > tgMaxFloodWait {
		return "flood_wait_cap_seconds is out of range"
	}
	return ""
}

func (h *Hub) tgAudit(w http.ResponseWriter, r *http.Request, id int64, a console.TGAccountAdmin) {
	n, ok := tgName(w, r)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 || offset > maxOffset {
		offset = 0
	}
	h.answer(w, func() (any, error) {
		rep, err := a.TGAudit(r.Context(), id, n, limit, offset)
		if err != nil {
			return nil, err
		}
		if rep.Entries == nil {
			rep.Entries = []tgagentv1.AuditEntry{}
		}
		return rep, nil
	})
}

// ── login ──────────────────────────────────────────────────────────────────

const (
	tgFieldMax = 256 // phone, code, password, flow id, name: far above any real value
	tgHashMax  = 128
	tgProxyMax = 300
)

// The secrets live only in these locals for the length of one request.

func (h *Hub) tgLoginStart(w http.ResponseWriter, r *http.Request, id int64, a console.TGAccountAdmin) {
	if !h.tgAllow(w, id, "start", 8) {
		return
	}
	var body struct {
		Name    string   `json:"name"`
		APIID   int      `json:"api_id"`
		APIHash string   `json:"api_hash"`
		Proxy   string   `json:"proxy"`
		Method  string   `json:"method"`
		Tags    []string `json:"tags"`
	}
	if !decode(w, r, &body) {
		return
	}
	body.Name, body.APIHash, body.Proxy = strings.TrimSpace(body.Name), strings.TrimSpace(body.APIHash), strings.TrimSpace(body.Proxy)
	switch {
	case !tgagentv1.ValidAccountName(body.Name):
		failWith(w, http.StatusBadRequest, "the name may use a-z, 0-9, _ and - (up to 32 characters)", "invalid_argument", "bad_name")
		return
	case body.APIID <= 0 || body.APIHash == "" || len(body.APIHash) > tgHashMax:
		failWith(w, http.StatusBadRequest, "api_id and api_hash are required", "invalid_argument", "bad_api")
		return
	case len(body.Proxy) > tgProxyMax:
		failWith(w, http.StatusBadRequest, "the proxy is too long", "invalid_argument", "bad_proxy")
		return
	case body.Method != tgagentv1.LoginMethodPhone && body.Method != tgagentv1.LoginMethodQR:
		failWith(w, http.StatusBadRequest, "method must be phone or qr", "invalid_argument", "bad_method")
		return
	case !validTagIDList(body.Tags):
		failWith(w, http.StatusBadRequest, "tags must be distinct tag ids (at most 16)", "invalid_argument", "bad_tags")
		return
	}
	h.answer(w, func() (any, error) {
		return a.TGLoginStart(r.Context(), id, console.TGLoginStart{Name: body.Name, APIID: body.APIID, APIHash: body.APIHash, Proxy: body.Proxy, Method: body.Method, Tags: body.Tags})
	})
}

func (h *Hub) tgLoginStep(step string) func(http.ResponseWriter, *http.Request, int64, console.TGAccountAdmin) {
	limit := 10 // phone, code, password: a person typing
	if step == console.TGStepQR || step == console.TGStepCancel {
		limit = 60 // the browser polls the QR every few seconds
	}
	return func(w http.ResponseWriter, r *http.Request, id int64, a console.TGAccountAdmin) {
		if !h.tgAllow(w, id, "step:"+step, limit) {
			return
		}
		var body struct {
			FlowID   string `json:"flow_id"`
			Phone    string `json:"phone"`
			Code     string `json:"code"`
			Password string `json:"password"`
		}
		if !decode(w, r, &body) {
			return
		}
		in := console.TGLoginStep{FlowID: strings.TrimSpace(body.FlowID)}
		// Only the field this step uses is passed on.
		switch step {
		case console.TGStepPhone:
			in.Phone = strings.TrimSpace(body.Phone)
		case console.TGStepCode:
			in.Code = strings.TrimSpace(body.Code)
		case console.TGStepPassword:
			in.Password = body.Password // spaces can be part of a password
		}
		if in.FlowID == "" || len(in.FlowID) > 64 || len(in.Phone) > tgFieldMax || len(in.Code) > tgFieldMax || len(in.Password) > tgFieldMax {
			failWith(w, http.StatusBadRequest, "malformed login step", "invalid_argument", "bad_step")
			return
		}
		if (step == console.TGStepPhone && in.Phone == "") || (step == console.TGStepCode && in.Code == "") || (step == console.TGStepPassword && in.Password == "") {
			failWith(w, http.StatusBadRequest, "that field is required", "invalid_argument", "bad_step")
			return
		}
		h.answer(w, func() (any, error) { return a.TGLoginStep(r.Context(), id, step, in) })
	}
}

// ── per-session rate limit ─────────────────────────────────────────────────

// tgLimiter is a fixed one-minute window per (session, kind). In memory, per
// replica: enough to stop a stuck script or a guessing loop from hammering
// the daemon (and Telegram) through one session.
type tgLimiter struct {
	mu  sync.Mutex
	win map[string]*tgWindow
}

type tgWindow struct {
	start time.Time
	n     int
}

func (l *tgLimiter) allow(id int64, kind string, limit int, now time.Time) (ok bool, retry int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.win == nil {
		l.win = map[string]*tgWindow{}
	}
	if len(l.win) > 1024 {
		for k, v := range l.win {
			if now.Sub(v.start) >= time.Minute {
				delete(l.win, k)
			}
		}
	}
	k := fmt.Sprintf("%d|%s", id, kind)
	v := l.win[k]
	if v == nil || now.Sub(v.start) >= time.Minute {
		l.win[k] = &tgWindow{start: now, n: 1}
		return true, 0
	}
	if v.n >= limit {
		return false, int(time.Minute.Seconds()-now.Sub(v.start).Seconds()) + 1
	}
	v.n++
	return true, 0
}

func (h *Hub) tgAllow(w http.ResponseWriter, id int64, kind string, limit int) bool {
	ok, retry := h.tg.allow(id, kind, limit, h.now())
	if ok {
		return true
	}
	w.Header().Set("Retry-After", strconv.Itoa(retry))
	failWith(w, http.StatusTooManyRequests, "too many attempts; wait a moment", "resource_exhausted", "rate_limited")
	return false
}
