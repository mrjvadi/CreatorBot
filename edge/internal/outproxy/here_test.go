package outproxy

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"testing"
)

func TestOnlyAListedPanelOfItsInstanceIsReachedFromHere(t *testing.T) {
	panel, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer panel.Close()
	go func() {
		for {
			c, err := panel.Accept()
			if err != nil {
				return
			}
			_, _ = io.WriteString(c, "panel\n")
			_ = c.Close()
		}
	}()
	here, err := ParseHere(" inst:a@Panel.example:443 , inst:z@panel.example:443")
	if err != nil {
		t.Fatal(err)
	}
	here.dial = func(ctx context.Context, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", panel.Addr().String())
	}
	// No edge serves anybody, so all that passes passes from here.
	r := &routes{list: map[string]Route{"inst:a": {}, "inst:b": {}}}
	srv := httptest.NewServer(New(key, r, here, slog.New(slog.DiscardHandler)))
	defer srv.Close()
	for name, c := range map[string]struct {
		inst, target string
		status       int
	}{
		"its panel":           {"inst:a", "panel.example:443", 200},
		"another port":        {"inst:a", "panel.example:5432", 503},
		"another host":        {"inst:a", "other.example:443", 503},
		"another's panel":     {"inst:b", "panel.example:443", 503},
		"listed but not tied": {"inst:z", "panel.example:443", 503},
	} {
		res, br, _ := ask(t, srv.Listener.Addr().String(), "CONNECT "+c.target, "", good(c.inst))
		if res.StatusCode != c.status {
			t.Errorf("%s: %d", name, res.StatusCode)
			continue
		}
		if line, _ := bufio.NewReader(br).ReadString('\n'); c.status == 200 && line != "panel\n" {
			t.Errorf("%s: %q", name, line)
		}
	}
}

func TestAListedNameMayNotLeadInside(t *testing.T) {
	here, err := ParseHere("inst:a@localhost:5432")
	if err != nil {
		t.Fatal(err)
	}
	if conn, err := here.dial(t.Context(), "localhost:5432"); err == nil {
		_ = conn.Close()
		t.Fatal("connected to an inner address")
	}
	for _, bad := range []string{"panel.example:443", "inst:a@panel.example", "@panel.example:443", "inst:a@:443"} {
		if _, err := ParseHere(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
