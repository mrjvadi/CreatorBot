package login

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/auth/qrlogin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/mrjvadi/tgagent/internal/connect"
	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/vault"
)

type gotdBackend struct {
	client *telegram.Client
	store  *vault.Store
	key    []byte
	h      home.Home
	p      Params
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

// GotdFactory connects with gotd, taking the encryption key from the
// environment or a key file (local CLI use).
func GotdFactory(ctx context.Context, h home.Home, p Params) (Backend, error) {
	key, err := vault.LoadKey(h, true)
	if err != nil {
		return nil, err
	}
	return gotdConnect(ctx, h, p, key)
}

// NewGotdFactory is the daemon variant: the key is given (from TGAGENT_KEY)
// and no key file is ever created.
func NewGotdFactory(key []byte) Factory {
	return func(ctx context.Context, h home.Home, p Params) (Backend, error) {
		return gotdConnect(ctx, h, p, key)
	}
}

// gotdConnect starts the client in a goroutine for the lifetime of the login
// (gotd requires being inside Run).
func gotdConnect(ctx context.Context, h home.Home, p Params, key []byte) (Backend, error) {
	var err error
	store, err := vault.NewStore(h, key)
	if err != nil {
		return nil, err
	}
	client, err := connect.NewClient(connect.Options{APIID: p.APIID, APIHash: p.APIHash, Store: store, Proxy: p.Proxy})
	if err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithCancel(context.Background())
	b := &gotdBackend{client: client, store: store, key: key, h: h, p: p, cancel: cancel, done: make(chan struct{})}
	ready := make(chan error, 1)
	go func() {
		defer close(b.done)
		err := client.Run(runCtx, func(c context.Context) error {
			ready <- nil
			<-c.Done()
			return nil
		})
		select {
		case ready <- err:
		default:
		}
	}()
	select {
	case err := <-ready:
		if err != nil {
			cancel()
			return nil, err
		}
	case <-ctx.Done():
		cancel()
		return nil, ctx.Err()
	}
	return b, nil
}

func (b *gotdBackend) SendCode(ctx context.Context, phone string) (string, error) {
	sc, err := b.client.Auth().SendCode(ctx, phone, auth.SendCodeOptions{})
	if err != nil {
		return "", err
	}
	s, ok := sc.(*tg.AuthSentCode)
	if !ok {
		return "", errors.New("unexpected auth response")
	}
	return s.PhoneCodeHash, nil
}

func (b *gotdBackend) SignIn(ctx context.Context, phone, code, hash string) error {
	_, err := b.client.Auth().SignIn(ctx, phone, code, hash)
	if errors.Is(err, auth.ErrPasswordAuthNeeded) {
		return ErrPasswordNeeded
	}
	return err
}

func (b *gotdBackend) Password(ctx context.Context, pw string) error {
	_, err := b.client.Auth().Password(ctx, pw)
	if errors.Is(err, auth.ErrPasswordInvalid) {
		return tgerr.New(400, "PASSWORD_HASH_INVALID")
	}
	return err
}

func (b *gotdBackend) QR(ctx context.Context) (QRState, error) {
	q := b.client.QR()
	tok, err := q.Export(ctx)
	var mig *qrlogin.MigrationNeededError
	if errors.As(err, &mig) {
		err = nil
		tok = qrlogin.Token{}
	}
	if err != nil {
		if tgerr.Is(err, "SESSION_PASSWORD_NEEDED") {
			return QRState{}, ErrPasswordNeeded
		}
		return QRState{}, err
	}
	if !tok.Empty() {
		return QRState{URL: tok.URL()}, nil
	}
	if _, err := q.Import(ctx); err != nil {
		if tgerr.Is(err, "SESSION_PASSWORD_NEEDED") {
			return QRState{}, ErrPasswordNeeded
		}
		return QRState{}, err
	}
	return QRState{Accepted: true}, nil
}

func (b *gotdBackend) Me(ctx context.Context) (Identity, error) {
	u, err := b.client.Self(ctx)
	if err != nil {
		return Identity{}, err
	}
	return Identity{ID: u.ID, Username: u.Username, Name: strings.TrimSpace(u.FirstName + " " + u.LastName)}, nil
}

func (b *gotdBackend) Commit(uid int64) error {
	if err := b.store.Commit(uid); err != nil {
		return err
	}
	return vault.SaveCreds(b.h, b.key, uid, b.p.APIID, b.p.APIHash)
}

func (b *gotdBackend) Close() {
	b.once.Do(func() {
		b.cancel()
		select {
		case <-b.done:
		case <-time.After(5 * time.Second):
		}
	})
}

// LogOutAccount calls auth.logOut with the stored session (used when removing
// an account from the web console). The caller holds the account lock.
func LogOutAccount(ctx context.Context, h home.Home) error {
	key, err := vault.LoadKey(h, false)
	if err != nil {
		return err
	}
	store, err := vault.NewStore(h, key)
	if err != nil {
		return err
	}
	id, hash, ok, err := vault.LoadCreds(h, key)
	if err != nil || !ok {
		return fmt.Errorf("api credentials are not stored for this account")
	}
	proxy := ""
	if c, err := readProxy(h); err == nil {
		proxy = c
	}
	client, err := connect.NewClient(connect.Options{APIID: id, APIHash: hash, Store: store, Proxy: proxy})
	if err != nil {
		return err
	}
	return client.Run(ctx, func(ctx context.Context) error {
		_, e := client.API().AuthLogOut(ctx)
		return e
	})
}
