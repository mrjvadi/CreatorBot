package edgetls

import (
	"context"
	"crypto/tls"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"sync/atomic"
	"testing"

	"github.com/caddyserver/certmagic"
)

const host = "shop.example.com"

// storage can be cut off, as the main server's is when it does not answer.
type storage struct {
	certmagic.FileStorage
	gone atomic.Bool
}

var errGone = errors.New("the main server does not answer")

func (s *storage) Load(ctx context.Context, key string) ([]byte, error) {
	if s.gone.Load() {
		return nil, errGone
	}
	return s.FileStorage.Load(ctx, key)
}

func (s *storage) Exists(ctx context.Context, key string) bool {
	return !s.gone.Load() && s.FileStorage.Exists(ctx, key)
}

type allow struct{ yes, asked atomic.Int64 }

func (a *allow) Allow(context.Context, string) (bool, error) {
	a.asked.Add(1)
	return a.yes.Load() == 1, nil
}

// start is an edge starting: nothing in memory, the certificates in st.
func start(t *testing.T, dir string, st *storage, a *allow) *Edge {
	t.Helper()
	e, err := New(Options{CertDir: dir, Storage: st, Mode: ModeLocal, Lookup: a, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// handshake returns the serial of the certificate e shows for host.
func handshake(e *Edge) (string, error) {
	c, s := net.Pipe()
	defer c.Close()
	defer s.Close()
	go func() { _ = tls.Server(s, e.TLSConfig()).Handshake(); s.Close() }()
	conn := tls.Client(c, &tls.Config{ServerName: host, InsecureSkipVerify: true}) //nolint:gosec // only the serial is read
	if err := conn.Handshake(); err != nil {
		return "", err
	}
	return conn.ConnectionState().PeerCertificates[0].SerialNumber.String(), nil
}

func setup(t *testing.T) (string, *storage, *allow, string) {
	t.Helper()
	dir := t.TempDir()
	st := &storage{FileStorage: certmagic.FileStorage{Path: t.TempDir()}}
	a := &allow{}
	a.yes.Store(1)
	first, err := handshake(start(t, dir, st, a)) // issues it
	if err != nil {
		t.Fatal(err)
	}
	return dir, st, a, first
}

func TestAPreloadedNameIsServedWithTheStorageGone(t *testing.T) {
	dir, st, a, first := setup(t)
	cold, warm := start(t, dir, st, a), start(t, dir, st, a)
	if err := warm.Preload(context.Background(), host); err != nil {
		t.Fatal(err)
	}
	st.gone.Store(true)
	a.yes.Store(0)
	asked := a.asked.Load()
	if got, err := handshake(warm); err != nil || got != first {
		t.Fatalf("%q %v", got, err)
	}
	if a.asked.Load() != asked {
		t.Fatal("the main server was asked")
	}
	if _, err := handshake(cold); err == nil {
		t.Fatal("without preloading this handshake should fail")
	}
}

func TestPreloadingAMissingCertificateIssuesNothing(t *testing.T) {
	a := &allow{}
	a.yes.Store(1)
	st := &storage{FileStorage: certmagic.FileStorage{Path: t.TempDir()}}
	e := start(t, t.TempDir(), st, a)
	if err := e.Preload(context.Background(), host); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%v", err)
	}
	keys, err := st.List(context.Background(), "certificates", true)
	if len(keys) != 0 || a.asked.Load() != 0 || len(e.cache.AllMatchingCertificates(host)) != 0 {
		t.Fatalf("something was issued: %v %v", keys, err)
	}
}

func TestARenewedCertificateReplacesTheOldOneInMemory(t *testing.T) {
	dir, st, a, first := setup(t)
	ctx := context.Background()
	quiet := start(t, dir, st, a)
	if err := quiet.Preload(ctx, host); err != nil {
		t.Fatal(err)
	}
	if err := start(t, dir, st, a).Config.RenewCertSync(ctx, host, true); err != nil {
		t.Fatal(err)
	}
	if err := quiet.Preload(ctx, host); err != nil {
		t.Fatal(err)
	}
	got, err := handshake(quiet)
	if err != nil || got == first || len(quiet.cache.AllMatchingCertificates(host)) != 1 {
		t.Fatalf("%q %q %v", first, got, err)
	}
}
