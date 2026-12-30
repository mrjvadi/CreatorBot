// Package login is the add-account state machine. It bridges Telegram's
// interactive auth (phone, code, optional 2FA, or QR) to a sequence of
// independent HTTP steps. Secrets typed into a step (phone, code, password,
// api_hash) are used for that step only: they are never logged, never put in
// an error, and never returned in a status.
package login

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/tgerr"

	"github.com/mrjvadi/tgagent/internal/accounts"
	"github.com/mrjvadi/tgagent/internal/audit"
	"github.com/mrjvadi/tgagent/internal/connect"
	"github.com/mrjvadi/tgagent/internal/home"
)

// Steps of a login.
const (
	StepPhone    = "phone"
	StepCode     = "code"
	StepPassword = "password"
	StepQR       = "qr"
	StepDone     = "done"
)

// ErrPasswordNeeded is returned by a Backend when Telegram wants the 2FA password.
var ErrPasswordNeeded = errors.New("2fa password needed")

// Identity of the account that just logged in.
type Identity struct {
	ID       int64
	Username string
	Name     string
}

// QRState is the result of one QR poll.
type QRState struct {
	URL      string // tg://login?token=...
	Accepted bool   // scanned; login completed
}

// Backend is the narrow slice of Telegram auth the flow needs. The real one
// wraps gotd; tests use a fake.
type Backend interface {
	SendCode(ctx context.Context, phone string) (hash string, err error)
	SignIn(ctx context.Context, phone, code, hash string) error // may return ErrPasswordNeeded
	Password(ctx context.Context, password string) error
	QR(ctx context.Context) (QRState, error) // may return ErrPasswordNeeded
	Me(ctx context.Context) (Identity, error)
	Commit(uid int64) error
	Close()
}

// Params of a new login. APIHash is a secret.
type Params struct {
	Name    string
	APIID   int
	APIHash string
	Proxy   string
	// Actor is the operator who started the login (audited); 0 if unknown.
	Actor int64
	// Tags are tag ids stored on the account when the login completes.
	Tags []string
}

// Factory creates a connected Backend whose session is stored in h.
type Factory func(ctx context.Context, h home.Home, p Params) (Backend, error)

// StepError is a user-facing (Persian) error for a step.
type StepError struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	RetryAfter int    `json:"retry_after_seconds,omitempty"`
	Fatal      bool   `json:"fatal,omitempty"`
}

func (e *StepError) Error() string { return e.Code }

// Status is what the UI sees. It never contains secrets.
type Status struct {
	Name    string     `json:"name"`
	Step    string     `json:"step"`
	QRURL   string     `json:"qr_url,omitempty"` // tg://login?token=…, to be rendered as a QR by the caller
	Display string     `json:"display,omitempty"`
	Error   *StepError `json:"error,omitempty"`
}

// Classify turns a Telegram/auth error into a Persian step error.
func Classify(err error) *StepError {
	var se *StepError
	if errors.As(err, &se) {
		return se
	}
	if d, ok := tgerr.AsFloodWait(err); ok {
		s := int(d.Seconds())
		return &StepError{Code: "flood_wait", Message: fmt.Sprintf("تلگرام درخواست‌های زیاد را محدود کرده است. %d ثانیه صبر کنید و دوباره تلاش کنید.", s), RetryAfter: s}
	}
	if rpc, ok := tgerr.As(err); ok {
		switch rpc.Type {
		case "PHONE_CODE_INVALID", "PHONE_CODE_EMPTY":
			return &StepError{Code: "code_invalid", Message: "کد اشتباه است. دوباره بررسی و وارد کنید."}
		case "PHONE_CODE_EXPIRED":
			return &StepError{Code: "code_expired", Message: "کد منقضی شده است. دوباره شماره را بفرستید تا کد تازه بگیرید."}
		case "PHONE_NUMBER_INVALID":
			return &StepError{Code: "phone_invalid", Message: "شماره نامعتبر است. با کد کشور وارد کنید، مثلاً ‎+98912…"}
		case "PHONE_NUMBER_BANNED":
			return &StepError{Code: "phone_banned", Message: "این شماره در تلگرام مسدود است.", Fatal: true}
		case "PHONE_NUMBER_FLOOD":
			return &StepError{Code: "phone_flood", Message: "برای این شماره بیش از حد کد درخواست شده است. چند ساعت بعد دوباره تلاش کنید."}
		case "PASSWORD_HASH_INVALID":
			return &StepError{Code: "password_invalid", Message: "رمز دومرحله‌ای اشتباه است."}
		case "API_ID_INVALID", "API_ID_PUBLISHED_FLOOD":
			return &StepError{Code: "api_invalid", Message: "api_id یا api_hash پذیرفته نشد. مقدارها را از my.telegram.org دوباره بردارید.", Fatal: true}
		case "SESSION_PASSWORD_NEEDED":
			return &StepError{Code: "password_needed", Message: "رمز دومرحله‌ای لازم است."}
		}
		return &StepError{Code: "telegram_error", Message: "تلگرام درخواست را نپذیرفت (" + rpc.Type + ")."}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return &StepError{Code: "timeout", Message: "پاسخی از تلگرام نیامد. اتصال یا پروکسی را بررسی و دوباره تلاش کنید."}
	}
	return &StepError{Code: "network", Message: "اتصال به تلگرام برقرار نشد. اینترنت یا پروکسی را بررسی کنید."}
}

var (
	phoneRE = regexp.MustCompile(`^\+?[0-9]{7,15}$`)
	codeRE  = regexp.MustCompile(`^[0-9]{3,8}$`)
	hashRE  = regexp.MustCompile(`^[0-9a-fA-F]{16,64}$`)
)

const (
	maxCodeTries     = 5
	maxPasswordTries = 5
	callTimeout      = 40 * time.Second
	qrMinInterval    = 1500 * time.Millisecond
	doneRetention    = time.Minute
)

type flow struct {
	name    string
	h       home.Home
	p       Params
	backend Backend
	lock    *home.Lock

	mu        sync.Mutex
	step      string
	phone     string
	hash      string
	codeTries int
	pwTries   int
	lastErr   *StepError
	display   string
	qrURL     string
	qrAt      time.Time
	active    time.Time
	finished  bool
	torn      bool
}

// Manager owns all running logins (at most one per account).
type Manager struct {
	Store   accounts.Store
	Factory Factory
	Idle    time.Duration
	Now     func() time.Time

	mu    sync.Mutex
	flows map[string]*flow
}

// NewManager builds a Manager; idle is the abandon timeout.
func NewManager(s accounts.Store, f Factory, idle time.Duration) *Manager {
	return &Manager{Store: s, Factory: f, Idle: idle, Now: time.Now, flows: map[string]*flow{}}
}

// Active reports whether a login for name is running in this process.
func (m *Manager) Active(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.flows[name]
	return f != nil && !f.finished
}

func fatal(msg string) *StepError { return &StepError{Code: "invalid_input", Message: msg} }

// Start creates the account directory, takes its lock and connects.
func (m *Manager) Start(ctx context.Context, p Params) (Status, error) {
	m.Sweep()
	if !accounts.ValidName(p.Name) {
		return Status{}, fatal("نام حساب فقط می‌تواند شامل a-z، 0-9، _ و - و حداکثر ۳۲ نویسه باشد.")
	}
	if p.APIID <= 0 || !hashRE.MatchString(p.APIHash) {
		return Status{}, fatal("api_id باید عدد مثبت و api_hash یک رشته‌ی hex (۳۲ نویسه) باشد.")
	}
	if p.Proxy != "" {
		if _, err := connect.DialerFromProxy(p.Proxy); err != nil {
			return Status{}, fatal("نشانی پروکسی باید به شکل socks5://host:port باشد.")
		}
	}
	m.mu.Lock()
	if _, busy := m.flows[p.Name]; busy {
		m.mu.Unlock()
		return Status{}, &StepError{Code: "busy", Message: "برای این حساب یک ورود در حال انجام است."}
	}
	if m.Store.Exists(p.Name) {
		m.mu.Unlock()
		return Status{}, &StepError{Code: "exists", Message: "حسابی با این نام از قبل وجود دارد."}
	}
	h, err := m.Store.Create(p.Name)
	if err != nil {
		m.mu.Unlock()
		return Status{}, &StepError{Code: "storage", Message: "ساخت پوشه‌ی حساب ممکن نشد."}
	}
	f := &flow{name: p.Name, h: h, p: p, step: StepPhone, active: m.Now()}
	m.flows[p.Name] = f
	m.mu.Unlock()

	fail := func(err error) (Status, error) {
		m.teardown(f, false)
		return Status{}, Classify(err)
	}
	lock, err := h.Lock()
	if err != nil {
		return fail(err)
	}
	f.lock = lock
	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	b, err := m.Factory(cctx, h, p)
	if err != nil {
		return fail(err)
	}
	f.mu.Lock()
	f.backend = b
	f.mu.Unlock()
	return f.status(), nil
}

func (m *Manager) get(name string) (*flow, error) {
	m.Sweep()
	m.mu.Lock()
	f := m.flows[name]
	m.mu.Unlock()
	if f == nil {
		return nil, &StepError{Code: "no_flow", Message: "ورودی در حال انجام نیست یا زمانش تمام شده است. از اول شروع کنید.", Fatal: true}
	}
	f.mu.Lock()
	f.active = m.Now()
	f.mu.Unlock()
	return f, nil
}

func (f *flow) status() Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.statusLocked()
}

func (f *flow) statusLocked() Status {
	st := Status{Name: f.name, Step: f.step, Display: f.display, Error: f.lastErr}
	if f.step == StepQR {
		st.QRURL = f.qrURL
	}
	return st
}

// Status returns the current step; during QR login it also polls Telegram.
func (m *Manager) Status(ctx context.Context, name string) (Status, error) {
	f, err := m.get(name)
	if err != nil {
		return Status{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.step == StepQR && !f.finished {
		m.pollQR(ctx, f)
	}
	return f.statusLocked(), nil
}

func (m *Manager) pollQR(ctx context.Context, f *flow) {
	if m.Now().Sub(f.qrAt) < qrMinInterval && f.qrURL != "" {
		return
	}
	f.qrAt = m.Now()
	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	st, err := f.backend.QR(cctx)
	switch {
	case errors.Is(err, ErrPasswordNeeded):
		f.step, f.lastErr, f.qrURL = StepPassword, nil, ""
	case err != nil:
		f.lastErr = Classify(err)
	case st.Accepted:
		m.finish(cctx, f)
	default:
		f.qrURL, f.lastErr = st.URL, nil
	}
}

// do runs a step under the flow lock.
func (m *Manager) do(name string, want []string, fn func(f *flow)) (Status, error) {
	f, err := m.get(name)
	if err != nil {
		return Status{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	ok := false
	for _, w := range want {
		ok = ok || f.step == w
	}
	if !ok || f.finished {
		return Status{}, &StepError{Code: "wrong_step", Message: "این مرحله اکنون مجاز نیست.", Fatal: false}
	}
	fn(f)
	st := f.statusLocked()
	return st, nil
}

// Phone sends the login code to the phone.
func (m *Manager) Phone(ctx context.Context, name, phone string) (Status, error) {
	phone = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(phone)
	if !phoneRE.MatchString(phone) {
		return Status{}, fatal("شماره را با کد کشور و فقط با رقم وارد کنید.")
	}
	return m.do(name, []string{StepPhone, StepCode}, func(f *flow) {
		cctx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		hash, err := f.backend.SendCode(cctx, phone)
		if err != nil {
			f.lastErr = Classify(err)
			f.step = StepPhone
			return
		}
		f.phone, f.hash, f.codeTries, f.lastErr, f.step = phone, hash, 0, nil, StepCode
	})
}

// Code signs in with the login code.
func (m *Manager) Code(ctx context.Context, name, code string) (Status, error) {
	code = strings.ReplaceAll(code, " ", "")
	if !codeRE.MatchString(code) {
		return Status{}, fatal("کد فقط شامل رقم است (۳ تا ۸ رقم).")
	}
	return m.do(name, []string{StepCode}, func(f *flow) {
		cctx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		err := f.backend.SignIn(cctx, f.phone, code, f.hash)
		switch {
		case err == nil:
			f.lastErr = nil
			m.finish(cctx, f)
		case errors.Is(err, ErrPasswordNeeded):
			f.step, f.lastErr = StepPassword, nil
		default:
			se := Classify(err)
			f.lastErr = se
			switch se.Code {
			case "code_expired":
				f.step, f.hash = StepPhone, ""
			case "code_invalid":
				if f.codeTries++; f.codeTries >= maxCodeTries {
					f.lastErr = &StepError{Code: "too_many", Message: "بیش از حد کد اشتباه وارد شد. ورود لغو شد.", Fatal: true}
					m.teardownLocked(f, false)
				}
			case "phone_banned", "api_invalid":
				m.teardownLocked(f, false)
			}
		}
	})
}

// Password completes the 2FA step.
func (m *Manager) Password(ctx context.Context, name, password string) (Status, error) {
	if password == "" || len(password) > 256 {
		return Status{}, fatal("رمز را وارد کنید.")
	}
	return m.do(name, []string{StepPassword}, func(f *flow) {
		cctx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		err := f.backend.Password(cctx, password)
		if err == nil {
			f.lastErr = nil
			m.finish(cctx, f)
			return
		}
		f.lastErr = Classify(err)
		if f.lastErr.Code == "password_invalid" {
			if f.pwTries++; f.pwTries >= maxPasswordTries {
				f.lastErr = &StepError{Code: "too_many", Message: "بیش از حد رمز اشتباه وارد شد. ورود لغو شد.", Fatal: true}
				m.teardownLocked(f, false)
			}
		}
	})
}

// StartQR switches to QR login.
func (m *Manager) StartQR(ctx context.Context, name string) (Status, error) {
	return m.do(name, []string{StepPhone, StepQR}, func(f *flow) {
		f.step, f.lastErr, f.qrURL = StepQR, nil, ""
		m.pollQR(ctx, f)
	})
}

// Cancel abandons a login and removes everything it created.
func (m *Manager) Cancel(name string) {
	m.mu.Lock()
	f := m.flows[name]
	m.mu.Unlock()
	if f != nil {
		f.mu.Lock()
		m.teardownLocked(f, false)
		f.mu.Unlock()
	}
}

// finish stores the session. Caller holds f.mu.
func (m *Manager) finish(ctx context.Context, f *flow) {
	me, err := f.backend.Me(ctx)
	if err == nil {
		err = f.backend.Commit(me.ID)
	}
	if err != nil {
		f.lastErr = &StepError{Code: "storage", Message: "ذخیره‌ی سشن ممکن نشد. ورود لغو شد.", Fatal: true}
		m.teardownLocked(f, false)
		return
	}
	display := me.Name
	if me.Username != "" {
		display = strings.TrimSpace(display + " @" + me.Username)
	}
	_ = accounts.SaveConfig(f.h, accounts.Config{Proxy: f.p.Proxy, Display: display, Username: me.Username, Tags: f.p.Tags})
	_ = audit.New(f.h).Log(audit.Entry{Time: m.Now().UTC(), Tool: "admin:account_added", Actor: f.p.Actor, Outcome: "ok"})
	for _, tg := range f.p.Tags {
		_ = audit.New(f.h).Log(audit.Entry{Time: m.Now().UTC(), Tool: "admin:tag_assign", Peer: tg, Actor: f.p.Actor, Outcome: "ok"})
	}
	f.display, f.step, f.lastErr, f.qrURL = display, StepDone, nil, ""
	m.teardownLocked(f, true)
}

func (m *Manager) teardown(f *flow, keep bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m.teardownLocked(f, keep)
}

// teardownLocked releases the backend and lock; unless keep, it also removes
// the account directory this flow created, so an abandoned login leaves nothing.
func (m *Manager) teardownLocked(f *flow, keep bool) {
	if f.torn {
		return
	}
	f.torn, f.finished = true, true
	f.phone, f.hash = "", ""
	if f.backend != nil {
		f.backend.Close()
	}
	if f.lock != nil {
		f.lock.Close()
	}
	if !keep {
		_ = os.RemoveAll(f.h.Dir)
		f.active = time.Time{} // swept right away on the next call
	} else {
		f.active = m.Now()
	}
}

// Sweep tears down abandoned logins and forgets finished ones.
func (m *Manager) Sweep() {
	now := m.Now()
	m.mu.Lock()
	var stale []*flow
	for name, f := range m.flows {
		f.mu.Lock()
		switch {
		case f.finished && now.Sub(f.active) >= doneRetention, f.finished && f.active.IsZero():
			delete(m.flows, name)
		case !f.finished && now.Sub(f.active) >= m.Idle:
			stale = append(stale, f)
		}
		f.mu.Unlock()
	}
	m.mu.Unlock()
	for _, f := range stale {
		m.teardown(f, false)
	}
}
