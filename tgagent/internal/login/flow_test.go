package login

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/tgerr"

	"github.com/mrjvadi/tgagent/internal/accounts"
	"github.com/mrjvadi/tgagent/internal/home"
)

const (
	seedPhone = "989121234567"
	seedCode  = "55501"
	seedPass  = "S3cretPassw0rd"
	seedHash  = "0123456789abcdef0123456789abcdef"
)

type fake struct {
	mu        sync.Mutex
	sendErr   error
	codeErrs  []error // consumed one per SignIn
	needPass  bool
	pwErrs    []error
	qrCalls   int
	qrScanAt  int
	closed    bool
	committed int64
	h         home.Home
}

func (f *fake) SendCode(context.Context, string) (string, error) {
	if f.sendErr != nil {
		return "", f.sendErr
	}
	return "hash", nil
}
func (f *fake) SignIn(_ context.Context, phone, code, hash string) error {
	if strings.TrimPrefix(phone, "+") != seedPhone || hash != "hash" {
		return errors.New("bad args")
	}
	if len(f.codeErrs) > 0 {
		e := f.codeErrs[0]
		f.codeErrs = f.codeErrs[1:]
		return e
	}
	if f.needPass {
		return ErrPasswordNeeded
	}
	return nil
}
func (f *fake) Password(_ context.Context, pw string) error {
	if len(f.pwErrs) > 0 {
		e := f.pwErrs[0]
		f.pwErrs = f.pwErrs[1:]
		return e
	}
	return nil
}
func (f *fake) QR(context.Context) (QRState, error) {
	f.qrCalls++
	if f.qrScanAt > 0 && f.qrCalls >= f.qrScanAt {
		return QRState{Accepted: true}, nil
	}
	return QRState{URL: "tg://login?token=QRSECRET"}, nil
}
func (f *fake) Me(context.Context) (Identity, error) {
	return Identity{ID: 42, Username: "owner", Name: "Owner Name"}, nil
}
func (f *fake) Commit(uid int64) error {
	f.committed = uid
	return os.WriteFile(f.h.Path("session.enc"), []byte("x"), 0o600)
}
func (f *fake) Close() { f.closed = true }

type env struct {
	m   *Manager
	st  accounts.Store
	fk  *fake
	now time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{st: accounts.Store{Root: home.Home{Dir: t.TempDir() + "/root"}}, fk: &fake{}, now: time.Unix(1_800_000_000, 0)}
	e.m = NewManager(e.st, func(_ context.Context, h home.Home, p Params) (Backend, error) {
		e.fk.h = h
		os.WriteFile(h.Path("key"), []byte("k"), 0o600) // created by the flow, must vanish on abandon
		return e.fk, nil
	}, 5*time.Minute)
	e.m.Now = func() time.Time { return e.now }
	return e
}

func params(name string) Params { return Params{Name: name, APIID: 1234, APIHash: seedHash} }

func tgErr(code int, typ string) error { return tgerr.New(code, typ) }

func TestHappyPath(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var all []Status
	st, err := e.m.Start(ctx, params("main"))
	if err != nil || st.Step != StepPhone {
		t.Fatalf("%+v %v", st, err)
	}
	all = append(all, st)
	if st, err = e.m.Phone(ctx, "main", "+98 912-123 4567"); err != nil || st.Step != StepCode {
		t.Fatalf("%+v %v", st, err)
	}
	all = append(all, st)
	if st, err = e.m.Code(ctx, "main", seedCode); err != nil || st.Step != StepDone || !strings.Contains(st.Display, "@owner") {
		t.Fatalf("%+v %v", st, err)
	}
	all = append(all, st)
	if e.fk.committed != 42 || !e.fk.closed {
		t.Fatal("not committed / backend not closed")
	}
	h, _ := e.st.Home("main")
	cfg, _ := accounts.LoadConfig(h)
	if cfg.Display == "" {
		t.Fatal("display not saved")
	}
	// Audit says "account added" and has no phone number.
	raw, _ := os.ReadFile(h.Path("audit.log"))
	if !strings.Contains(string(raw), "account_added") || strings.Contains(string(raw), "9121234567") {
		t.Fatalf("audit: %s", raw)
	}
	// Lock was released: mcp could take it now.
	if l, err := h.Lock(); err != nil {
		t.Fatalf("lock still held: %v", err)
	} else {
		l.Close()
	}
	b, _ := json.Marshal(all)
	for _, secret := range []string{seedPhone, "9121234567", seedCode, seedHash} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("status leaks %q: %s", secret, b)
		}
	}
}

func TestWrongCodeThenRight(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.m.Start(ctx, params("a"))
	e.m.Phone(ctx, "a", seedPhone)
	e.fk.codeErrs = []error{tgErr(400, "PHONE_CODE_INVALID")}
	st, err := e.m.Code(ctx, "a", "11111")
	if err != nil || st.Step != StepCode || st.Error == nil || st.Error.Code != "code_invalid" || !strings.Contains(st.Error.Message, "کد") {
		t.Fatalf("%+v %v", st, err)
	}
	if st, _ = e.m.Code(ctx, "a", seedCode); st.Step != StepDone {
		t.Fatalf("%+v", st)
	}
}

func TestTwoFactor(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.fk.needPass = true
	e.m.Start(ctx, params("a"))
	e.m.Phone(ctx, "a", seedPhone)
	st, _ := e.m.Code(ctx, "a", seedCode)
	if st.Step != StepPassword {
		t.Fatalf("%+v", st)
	}
	e.fk.pwErrs = []error{tgErr(400, "PASSWORD_HASH_INVALID")}
	st, _ = e.m.Password(ctx, "a", "wrong")
	if st.Step != StepPassword || st.Error.Code != "password_invalid" {
		t.Fatalf("%+v", st)
	}
	st, _ = e.m.Password(ctx, "a", seedPass)
	if st.Step != StepDone {
		t.Fatalf("%+v", st)
	}
	if _, err := e.m.Password(ctx, "a", seedPass); err == nil {
		t.Fatal("password step reusable after done")
	}
}

func TestFloodAndExpiredAndPhoneFlood(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.m.Start(ctx, params("a"))
	e.fk.sendErr = tgErr(420, "FLOOD_WAIT_37")
	st, _ := e.m.Phone(ctx, "a", seedPhone)
	if st.Step != StepPhone || st.Error.Code != "flood_wait" || st.Error.RetryAfter != 37 {
		t.Fatalf("%+v", st.Error)
	}
	e.fk.sendErr = tgErr(400, "PHONE_NUMBER_FLOOD")
	st, _ = e.m.Phone(ctx, "a", seedPhone)
	if st.Error.Code != "phone_flood" {
		t.Fatalf("%+v", st.Error)
	}
	e.fk.sendErr = nil
	e.m.Phone(ctx, "a", seedPhone)
	e.fk.codeErrs = []error{tgErr(400, "PHONE_CODE_EXPIRED")}
	st, _ = e.m.Code(ctx, "a", seedCode)
	if st.Step != StepPhone || st.Error.Code != "code_expired" {
		t.Fatalf("expired code must send the user back to the phone step: %+v", st)
	}
	// And the retry works.
	if st, _ = e.m.Phone(ctx, "a", seedPhone); st.Step != StepCode {
		t.Fatalf("%+v", st)
	}
}

func TestAbandonLeavesNothingAndReleasesLock(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.m.Start(ctx, params("gone"))
	e.m.Phone(ctx, "gone", seedPhone)
	h, _ := e.st.Home("gone")
	if _, err := os.Stat(h.Path("key")); err != nil {
		t.Fatal("flow should have created files")
	}
	e.now = e.now.Add(4 * time.Minute)
	e.m.Sweep()
	if !e.m.Active("gone") {
		t.Fatal("torn down too early")
	}
	e.now = e.now.Add(2 * time.Minute)
	e.m.Sweep()
	if e.m.Active("gone") || !e.fk.closed {
		t.Fatal("not torn down")
	}
	if _, err := os.Stat(h.Dir); !os.IsNotExist(err) {
		t.Fatalf("abandoned login left files: %v", err)
	}
	if _, err := e.m.Code(ctx, "gone", seedCode); err == nil {
		t.Fatal("step accepted after teardown")
	}
	// The name is free again.
	if _, err := e.m.Start(ctx, params("gone")); err != nil {
		t.Fatalf("restart: %v", err)
	}
}

func TestExplicitCancelAndStartFailure(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.m.Start(ctx, params("c"))
	e.m.Cancel("c")
	h, _ := e.st.Home("c")
	if _, err := os.Stat(h.Dir); !os.IsNotExist(err) {
		t.Fatal("cancel left files")
	}
	e.m.Factory = func(context.Context, home.Home, Params) (Backend, error) {
		return nil, errors.New("dial tcp: proxy refused " + seedHash)
	}
	_, err := e.m.Start(ctx, params("d"))
	var se *StepError
	if !errors.As(err, &se) || strings.Contains(se.Message, seedHash) {
		t.Fatalf("%v", err)
	}
	h2, _ := e.st.Home("d")
	if _, err := os.Stat(h2.Dir); !os.IsNotExist(err) {
		t.Fatal("failed start left files")
	}
}

func TestOnlyOneLoginPerAccount(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.m.Start(ctx, params("one")); err != nil {
		t.Fatal(err)
	}
	_, err := e.m.Start(ctx, params("one"))
	var se *StepError
	if !errors.As(err, &se) || se.Code != "busy" {
		t.Fatalf("%v", err)
	}
	// An existing finished account can't be re-added either.
	e.m.Phone(ctx, "one", seedPhone)
	e.m.Code(ctx, "one", seedCode)
	if _, err := e.m.Start(ctx, params("one")); err == nil {
		t.Fatal("existing account accepted")
	}
	// Held by another process (e.g. mcp): refused, nothing left behind.
	h, _ := e.st.Create("locked")
	l, _ := h.Lock()
	defer l.Close()
	if _, err := e.m.Start(ctx, params("locked")); err == nil {
		t.Fatal("start must fail on an existing directory")
	}
}

func TestTooManyWrongCodesTearsDown(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.m.Start(ctx, params("w"))
	e.m.Phone(ctx, "w", seedPhone)
	var st Status
	for i := 0; i < maxCodeTries; i++ {
		e.fk.codeErrs = []error{tgErr(400, "PHONE_CODE_INVALID")}
		st, _ = e.m.Code(ctx, "w", "99999")
	}
	if st.Error == nil || !st.Error.Fatal {
		t.Fatalf("%+v", st.Error)
	}
	h, _ := e.st.Home("w")
	if _, err := os.Stat(h.Dir); !os.IsNotExist(err) {
		t.Fatal("files left")
	}
}

func TestInputValidation(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, p := range []Params{
		{Name: "../x", APIID: 1, APIHash: seedHash}, {Name: "A", APIID: 1, APIHash: seedHash},
		{Name: "ok", APIID: 0, APIHash: seedHash}, {Name: "ok", APIID: 1, APIHash: "short"},
		{Name: "ok", APIID: 1, APIHash: seedHash, Proxy: "http://x:1"},
	} {
		if _, err := e.m.Start(ctx, p); err == nil {
			t.Errorf("%+v accepted", p)
		}
	}
	e.m.Start(ctx, params("ok"))
	if _, err := e.m.Phone(ctx, "ok", "abc"); err == nil {
		t.Error("bad phone accepted")
	}
	if _, err := e.m.Code(ctx, "ok", "12"); err == nil {
		t.Error("bad code accepted")
	}
	if _, err := e.m.Code(ctx, "ok", seedCode); err == nil {
		t.Error("code before phone accepted")
	}
}

func TestQR(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.fk.qrScanAt = 3
	e.m.Start(ctx, params("q"))
	st, err := e.m.StartQR(ctx, "q")
	if err != nil || st.Step != StepQR || !strings.HasPrefix(st.QRURL, "tg://login") {
		t.Fatalf("%+v %v", st, err)
	}
	for i := 0; i < 5 && st.Step != StepDone; i++ {
		e.now = e.now.Add(2 * time.Second)
		st, _ = e.m.Status(ctx, "q")
	}
	if st.Step != StepDone || st.QRURL != "" {
		t.Fatalf("%+v", st)
	}
}
