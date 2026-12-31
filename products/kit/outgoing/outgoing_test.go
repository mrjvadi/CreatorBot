package outgoing

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

// proxy is a minimal CONNECT proxy answering with status; 200 connects to to.
func proxy(t *testing.T, status int, reason, to string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || !strings.HasPrefix(r.Header.Get("Proxy-Authorization"), "Basic ") {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		if status != 200 {
			if reason != "" {
				w.Header().Set(productv1.HeaderOutgoingReason, reason)
			}
			w.WriteHeader(status)
			return
		}
		up, err := net.Dial("tcp", to)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		c, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { _, _ = io.Copy(up, buf); _ = up.Close() }()
		_, _ = io.Copy(c, up)
		_ = c.Close()
	}))
	t.Cleanup(srv.Close)
	return srv
}

func get(e Exit, url string) (string, error) {
	res, err := (&http.Client{Transport: e.Transport()}).Get(url)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	return string(b), err
}

func through(srv *httptest.Server) Exit {
	return New("http://inst%3Aa:secretpassword@" + srv.Listener.Addr().String())
}

func TestEveryConnectionIsMadeByTheProxyOrNotAtAll(t *testing.T) {
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "panel") }))
	defer panel.Close()
	// The panel is on loopback, which an environment proxy would skip.
	if got, err := get(through(proxy(t, 200, "", panel.Listener.Addr().String())), "http://panel.invalid/"); err != nil || got != "panel" {
		t.Fatal(got, err)
	}
	for name, c := range map[string]struct {
		exit   Exit
		noExit bool
	}{
		"no edge":         {through(proxy(t, 503, productv1.OutgoingNoExit, "")), true},
		"bad credential":  {through(proxy(t, 407, "", "")), true},
		"proxy is down":   {New("http://a:b@127.0.0.1:1"), true},
		"broken variable": {New("::nonsense"), true},
		"panel is down":   {through(proxy(t, 502, "", "")), false},
		"address refused": {through(proxy(t, 403, "", "")), false},
	} {
		_, err := get(c.exit, panel.URL)
		if err == nil || errors.Is(err, ErrNoExit) != c.noExit {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "secretpassword") {
			t.Errorf("%s: the credential is in the error", name)
		}
	}
}

func TestWithoutTheVariableTheTransportIsGuardedDirect(t *testing.T) {
	t.Setenv(productv1.EnvOutgoingURL, "")
	tr := Transport()
	def := defaultTransport()
	// Direct mode: guarded dialer, no environment proxy honoured.
	if FromEnv().On() || tr.DialContext == nil || tr.IdleConnTimeout != def.IdleConnTimeout || tr.Proxy != nil {
		t.Fatalf("%+v", tr)
	}
	if _, err := (Exit{}).Info(context.Background()); !errors.Is(err, ErrNoExit) {
		t.Fatal(err)
	}
}

func TestDownIsSaidOnlyOfAProxyThatCannotServe(t *testing.T) {
	if New("").Down(context.Background()) {
		t.Fatal("a direct instance has no way out to lose")
	}
	if !New("http://inst:secret@127.0.0.1:1").Down(context.Background()) {
		t.Fatal("a proxy that does not answer is down")
	}
}
