package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"syscall"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/auth/qrlogin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"golang.org/x/term"
	"rsc.io/qr"

	"github.com/mrjvadi/tgagent/internal/accounts"
	"github.com/mrjvadi/tgagent/internal/connect"
	"github.com/mrjvadi/tgagent/internal/vault"
)

const maxAttempts = 3

func prompt(r *bufio.Reader, label string, secret bool) (string, error) {
	fmt.Fprint(os.Stderr, label)
	if secret {
		b, err := term.ReadPassword(int(syscall.Stdin))
		fmt.Fprintln(os.Stderr)
		return strings.TrimSpace(string(b)), err
	}
	s, err := r.ReadString('\n')
	return strings.TrimSpace(s), err
}

func cmdLogin(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	useQR := fs.Bool("qr", false, "log in by scanning a QR code with another Telegram app")
	acct := fs.String("account", "", "account name to create (default: TGAGENT_ACCOUNT)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !term.IsTerminal(int(syscall.Stdin)) {
		return errors.New("login needs an interactive terminal: run it yourself, never through an agent or a pipe")
	}
	s, err := accounts.NewStore()
	if err != nil {
		return err
	}
	name := *acct
	if name == "" {
		name = os.Getenv("TGAGENT_ACCOUNT")
	}
	if name == "" {
		if names, _ := s.List(); len(names) == 0 {
			name = "main"
		} else {
			return fmt.Errorf("several accounts exist (%s): pass --account NAME (an existing one to see its state, or a new name to add)", strings.Join(names, ", "))
		}
	}
	if !accounts.ValidName(name) {
		return fmt.Errorf("invalid account name %q: use 1-32 characters from a-z, 0-9, _ and -", name)
	}
	created := false
	h, err := s.Home(name)
	if err != nil {
		return err
	}
	if s.Exists(name) {
		if vault.Exists(h) {
			return fmt.Errorf("account %q is already logged in; run `tgagent logout --account %s` first", name, name)
		}
	} else {
		if h, err = s.Create(name); err != nil {
			return err
		}
		created = true
	}
	ok := false
	defer func() {
		if !ok && created {
			_ = os.RemoveAll(h.Dir) // a failed login leaves nothing behind
		}
	}()
	lock, err := h.Lock()
	if err != nil {
		return err
	}
	defer lock.Close()
	apiID, apiHash, err := apiCreds(h, nil)
	if err != nil {
		return err
	}
	key, err := vault.LoadKey(h, true)
	if err != nil {
		return err
	}
	store, err := vault.NewStore(h, key)
	if err != nil {
		return err
	}

	opts := connect.Options{APIID: apiID, APIHash: apiHash, Store: store, Proxy: accounts.EffectiveProxy(h)}
	var loggedIn qrlogin.LoggedIn
	if *useQR {
		d := tg.NewUpdateDispatcher()
		loggedIn = qrlogin.OnLoginToken(d)
		opts.UpdateHandler = d
	}
	client, err := connect.NewClient(opts)
	if err != nil {
		return err
	}
	in := bufio.NewReader(os.Stdin)
	err = client.Run(ctx, func(ctx context.Context) error {
		st, err := client.Auth().Status(ctx)
		if err != nil {
			return fmt.Errorf("cannot reach Telegram: %w", err)
		}
		if !st.Authorized {
			if *useQR {
				err = qrFlow(ctx, client, in, apiID, apiHash, loggedIn)
			} else {
				err = codeFlow(ctx, client.Auth(), in)
			}
			if err != nil {
				return err
			}
		}
		me, err := client.Self(ctx)
		if err != nil {
			return err
		}
		if err := store.Commit(me.ID); err != nil {
			return err
		}
		if err := vault.SaveCreds(h, key, me.ID, apiID, apiHash); err != nil {
			return err
		}
		display := strings.TrimSpace(me.FirstName + " " + me.LastName)
		_ = accounts.SaveConfig(h, accounts.Config{Display: display, Username: me.Username})
		ok = true
		who := me.Username
		if who != "" {
			who = "@" + who
		}
		fmt.Fprintf(os.Stderr, "Logged in as %s (id %d). Account %q saved encrypted in %s.\n", who, me.ID, name, h.Dir)
		fmt.Fprintf(os.Stderr, "Default write policy: Saved Messages only (add bots by @name in %s).\n", h.Path("policy.json"))
		return nil
	})
	return err
}

func floodRetry(ctx context.Context, err error) (retry bool, out error) {
	ok, werr := tgerr.FloodWait(ctx, err)
	return ok, werr
}

// codeFlow: phone -> code -> optional 2FA password, re-asking only the failed step.
func codeFlow(ctx context.Context, ac *auth.Client, in *bufio.Reader) error {
	phone, err := prompt(in, "Phone number (international format, e.g. +98912...): ", false)
	if err != nil || phone == "" {
		return errors.New("no phone number given")
	}
	var sent *tg.AuthSentCode
	for {
		sc, err := ac.SendCode(ctx, phone, auth.SendCodeOptions{})
		if err != nil {
			if retry, werr := floodRetry(ctx, err); retry {
				continue
			} else if werr != err {
				return werr
			}
			return fmt.Errorf("sending the code failed: %w", err)
		}
		s, ok := sc.(*tg.AuthSentCode)
		if !ok {
			return errors.New("unexpected response while requesting the code")
		}
		sent = s
		break
	}
	needPassword := false
	for attempt := 0; attempt < maxAttempts; attempt++ {
		code, err := prompt(in, "Login code (hidden): ", true)
		if err != nil {
			return err
		}
		_, err = ac.SignIn(ctx, phone, code, sent.PhoneCodeHash)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, auth.ErrPasswordAuthNeeded):
			needPassword = true
		case tgerr.Is(err, "PHONE_CODE_INVALID", "PHONE_CODE_EMPTY"):
			fmt.Fprintln(os.Stderr, "Wrong code, try again.")
			continue
		case tgerr.Is(err, "PHONE_CODE_EXPIRED"):
			return errors.New("the code expired; run `tgagent login` again")
		default:
			return fmt.Errorf("sign in failed: %w", err)
		}
		break
	}
	if !needPassword {
		return errors.New("too many wrong codes")
	}
	return passwordFlow(ctx, ac, in)
}

func passwordFlow(ctx context.Context, ac *auth.Client, in *bufio.Reader) error {
	for attempt := 0; attempt < maxAttempts; attempt++ {
		pw, err := prompt(in, "Two-step verification password (hidden): ", true)
		if err != nil {
			return err
		}
		_, err = ac.Password(ctx, pw)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, auth.ErrPasswordInvalid), tgerr.Is(err, "PASSWORD_HASH_INVALID"):
			fmt.Fprintln(os.Stderr, "Wrong password, try again.")
		default:
			return fmt.Errorf("password step failed: %w", err)
		}
	}
	return errors.New("too many wrong passwords")
}

func qrFlow(ctx context.Context, client *telegram.Client, in *bufio.Reader, apiID int, apiHash string, loggedIn qrlogin.LoggedIn) error {
	q := client.QR()
	_, err := q.Auth(ctx, loggedIn, func(_ context.Context, t qrlogin.Token) error {
		fmt.Fprintln(os.Stderr, "\nScan this QR in Telegram on your phone: Settings > Devices > Link Desktop Device")
		printQR(t.URL())
		return nil
	})
	if err != nil {
		if tgerr.Is(err, "SESSION_PASSWORD_NEEDED") {
			return passwordFlow(ctx, client.Auth(), in)
		}
		return fmt.Errorf("QR login failed: %w", err)
	}
	return nil
}

func printQR(content string) {
	c, err := qr.Encode(content, qr.L)
	if err != nil {
		fmt.Fprintln(os.Stderr, "(cannot render QR)")
		return
	}
	var sb strings.Builder
	n := c.Size
	for y := -1; y < n+1; y += 2 {
		for x := -1; x < n+1; x++ {
			top, bottom := c.Black(x, y), c.Black(x, y+1)
			switch {
			case top && bottom:
				sb.WriteString("█")
			case top:
				sb.WriteString("▀")
			case bottom:
				sb.WriteString("▄")
			default:
				sb.WriteString(" ")
			}
		}
		sb.WriteString("\n")
	}
	fmt.Fprint(os.Stderr, sb.String())
}

func cmdLogout(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("logout", flag.ContinueOnError)
	local := fs.Bool("local", false, "only delete the local session (does not end it on Telegram)")
	acct := fs.String("account", "", "account name (default: TGAGENT_ACCOUNT, or the only account)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	name, h, err := resolveAccount(*acct)
	if err != nil {
		return err
	}
	if !vault.Exists(h) {
		fmt.Fprintln(os.Stderr, "not logged in")
		return nil
	}
	lock, err := h.Lock()
	if err != nil {
		return err
	}
	defer lock.Close()

	if !*local {
		key, err := vault.LoadKey(h, false)
		if err != nil {
			return err
		}
		store, err := vault.NewStore(h, key)
		if err != nil {
			return err
		}
		apiID, apiHash, err := apiCreds(h, key)
		if err != nil {
			return err
		}
		client, err := connect.NewClient(connect.Options{APIID: apiID, APIHash: apiHash, Store: store, Proxy: accounts.EffectiveProxy(h)})
		if err != nil {
			return err
		}
		err = client.Run(ctx, func(ctx context.Context) error {
			_, e := client.API().AuthLogOut(ctx)
			return e
		})
		if err != nil {
			return fmt.Errorf("auth.logOut failed (%w); the local session was kept. Use `tgagent logout --account %s --local` to delete it anyway, then end the session in Telegram > Settings > Devices", err, name)
		}
	}
	if err := vault.Remove(h); err != nil {
		return err
	}
	if vault.KeySource() == "file" {
		_ = vault.RemoveKeyFile(h)
	}
	fmt.Fprintf(os.Stderr, "account %q logged out; local session deleted\n", name)
	return nil
}
