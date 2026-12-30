package outproxy

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/netguard"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/edge/internal/exit"
)

var key = []byte(strings.Repeat("s", 32))

type routes struct {
	list map[string]Route
	stay []string
}

func (r *routes) Route(i string) (Route, bool) { x, ok := r.list[i]; return x, ok }
func (r *routes) Stay(_ context.Context, i string, s bool) error {
	r.stay = append(r.stay, fmt.Sprintf("%s=%v", i, s))
	return nil
}

func auth(inst, password string) string {
	return "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(inst+":"+password))
}

func good(inst string) string { return auth(inst, productv1.OutgoingPassword(key, inst)) }

func ask(t *testing.T, addr, line, body string, headers ...string) (*http.Response, *bufio.Reader, net.Conn) {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	fmt.Fprintf(conn, "%s HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n", line, len(body))
	for _, h := range headers {
		fmt.Fprintf(conn, "%s\r\n", h)
	}
	_, _ = io.WriteString(conn, "\r\n"+body)
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, &http.Request{Method: strings.Fields(line)[0]})
	if err != nil {
		t.Fatal(err)
	}
	return res, br, conn
}

func TestOnlyATiedInstanceWithItsPasswordGetsThroughItsEdge(t *testing.T) {
	// The panel echoes one line.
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
			go func() {
				line, _ := bufio.NewReader(c).ReadString('\n')
				_, _ = io.WriteString(c, "got "+line)
				_ = c.Close()
			}()
		}
	}()
	// The edge's exit, allowed to reach loopback for this test.
	edge := httptest.NewServer(&exit.Handler{Guard: &netguard.Guard{Allow: func(netip.AddrPort) bool { return true }}})
	defer edge.Close()
	dial := func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", edge.Listener.Addr().String())
	}
	used := 0
	r := &routes{list: map[string]Route{
		"inst:a": {Address: "192.0.2.1", Dial: dial, Used: func() { used++ }},
		"inst:b": {Address: "192.0.2.2"},
		"inst:c": {Address: "192.0.2.3", Dial: func(context.Context) (net.Conn, error) { return nil, io.EOF }, Used: func() {}},
	}}
	var logs bytes.Buffer
	srv := httptest.NewServer(New(key, r, nil, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))))
	defer srv.Close()
	addr, target := srv.Listener.Addr().String(), "CONNECT "+panel.Addr().String()

	for name, c := range map[string]struct {
		headers []string
		status  int
		reason  string
	}{
		"no password":          {nil, 407, ""},
		"another's password":   {[]string{auth("inst:a", productv1.OutgoingPassword(key, "inst:b"))}, 407, ""},
		"not tied":             {[]string{good("inst:z")}, 503, productv1.OutgoingNoExit},
		"edge not serving":     {[]string{good("inst:b")}, 503, productv1.OutgoingNoExit},
		"edge does not answer": {[]string{good("inst:c")}, 503, productv1.OutgoingNoExit},
	} {
		res, _, _ := ask(t, addr, target, "", c.headers...)
		if res.StatusCode != c.status || res.Header.Get(productv1.HeaderOutgoingReason) != c.reason {
			t.Errorf("%s: %d %q", name, res.StatusCode, res.Header.Get(productv1.HeaderOutgoingReason))
		}
	}
	res, br, conn := ask(t, addr, target, "", good("inst:a"))
	if res.StatusCode != 200 {
		t.Fatal(res.Status)
	}
	_, _ = io.WriteString(conn, "hi\n")
	if line, _ := br.ReadString('\n'); line != "got hi\n" || used != 1 {
		t.Fatalf("%q %d", line, used)
	}
	if res, _, _ := ask(t, addr, "GET http://example.com/", "", good("inst:a")); res.StatusCode != 403 {
		t.Error("forwarded a plain request:", res.StatusCode)
	}
	res, br, _ = ask(t, addr, "GET /exit", "", good("inst:b"))
	body, _ := io.ReadAll(io.LimitReader(br, res.ContentLength))
	if res.StatusCode != 200 || !strings.Contains(string(body), `"192.0.2.2"`) || !strings.Contains(string(body), `"up":false`) {
		t.Fatalf("%s %s", res.Status, body)
	}
	// Up is what the edge answers now, not what the tunnel was last thought.
	for inst, up := range map[string]string{"inst:a": `"up":true`, "inst:c": `"up":false`} {
		res, br, _ = ask(t, addr, "GET /exit", "", good(inst))
		if body, _ = io.ReadAll(io.LimitReader(br, res.ContentLength)); !strings.Contains(string(body), up) {
			t.Errorf("%s: %s", inst, body)
		}
	}
	if res, _, _ = ask(t, addr, "POST /exit", `{"stay":true}`, good("inst:a")); res.StatusCode != 204 || len(r.stay) != 1 || r.stay[0] != "inst:a=true" {
		t.Fatal(res.Status, r.stay)
	}
	if strings.Contains(logs.String(), productv1.OutgoingPassword(key, "inst:a")) || strings.Contains(logs.String(), panel.Addr().String()) {
		t.Fatalf("a secret or a panel address in the log: %s", logs.String())
	}
}

func TestAnInstanceHasALimitOfOpenConnections(t *testing.T) {
	p := New(key, &routes{}, nil, slog.New(slog.DiscardHandler))
	for range connections {
		if _, ok := p.take("inst:a"); !ok {
			t.Fatal("refused under the limit")
		}
	}
	if _, ok := p.take("inst:a"); ok {
		t.Fatal("over the limit")
	}
	u, ok := p.take("inst:b")
	if !ok {
		t.Fatal("another instance was refused")
	}
	if p.count(u)(int(dailyBytes)) {
		t.Fatal("the day's bytes are not bounded")
	}
}
