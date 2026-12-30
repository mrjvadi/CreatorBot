package hub

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
)

func TestStatusWebSocketProxy(t *testing.T) {
	h := newHarness(t)
	const snapshot = `{"paused":false}`
	product := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := panelv1.Verify(h.pub, r.Header.Get(panelv1.HeaderIdentity), "inst-a", h.now)
		if err != nil || id.TelegramID != 100 || r.URL.RequestURI() != "/api/status/ws" ||
			r.Header.Get(panelv1.HeaderPrefix) != "/bots/inst-a" || r.Header.Get("Cookie") != "" ||
			r.Header.Get("Origin") != "" || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "unexpected upstream handshake", http.StatusBadRequest)
			return
		}

		// Emit a real 101 and a single unmasked text frame from the stand-in product.
		key := r.Header.Get("Sec-WebSocket-Key")
		digest := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		w.Header().Set("Upgrade", "websocket")
		w.Header().Set("Connection", "Upgrade")
		w.Header().Set("Sec-WebSocket-Accept", base64.StdEncoding.EncodeToString(digest[:]))
		w.Header().Set("Set-Cookie", "product=leak")
		conn, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_, _ = buf.WriteString("HTTP/1.1 101 Switching Protocols\r\n")
		_ = w.Header().Write(buf)
		_, _ = buf.WriteString("\r\n")
		_, _ = buf.Write([]byte{0x81, byte(len(snapshot))})
		_, _ = buf.WriteString(snapshot)
		_ = buf.Flush()
	}))
	defer product.Close()
	h.h.dir.(*fakeDir).bots[0].AdminURL = product.URL
	server := httptest.NewServer(h.h)
	defer server.Close()
	cookie := h.login(100)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	for _, tc := range []struct {
		name, instance, origin string
		loggedIn               bool
		want                   int
	}{
		{"no session", "inst-a", public, false, http.StatusUnauthorized},
		{"other bot", "inst-b", public, true, http.StatusNotFound},
		{"foreign origin", "inst-a", "https://foreign.example", true, http.StatusForbidden},
		{"missing origin", "inst-a", "", true, http.StatusForbidden},
		{"authorized", "inst-a", public, true, http.StatusSwitchingProtocols},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/bots/"+tc.instance+"/api/status/ws", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")
			req.Header.Set("Sec-WebSocket-Version", "13")
			req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			req.Header.Set(panelv1.HeaderIdentity, "untrusted client identity")
			req.Header.Set(panelv1.HeaderPrefix, "/bots/inst-b")
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.loggedIn {
				req.AddCookie(cookie)
			}
			resp, err := server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Fatalf("got %d, want %d", resp.StatusCode, tc.want)
			}
			if tc.want == http.StatusSwitchingProtocols {
				frame := make([]byte, len(snapshot)+2)
				if _, err := io.ReadFull(resp.Body, frame); err != nil {
					t.Fatal(err)
				}
				if frame[0] != 0x81 || int(frame[1]) != len(snapshot) || string(frame[2:]) != snapshot {
					t.Fatalf("unexpected snapshot frame: %q", frame)
				}
				if resp.Header.Get("Set-Cookie") != "" {
					t.Fatal("proxy forwarded product cookie")
				}
			}
		})
	}
}
