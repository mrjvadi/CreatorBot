// Package edgenode is the public face of the platform on an edge server: it
// terminates TLS and passes subscription requests into the tunnel to the main
// server. It holds no platform secret: its only key is its own tunnel key, and
// whether a name may have a certificate is the main server's answer.
package edgenode

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/edge/internal/certstore"
	"github.com/mrjvadi/edge/internal/edgetls"
	"github.com/mrjvadi/edge/internal/inbox"
	"github.com/mrjvadi/edge/internal/proxy"
	"github.com/mrjvadi/edge/internal/tunnel"
)

// Options configure New.
type Options struct {
	// Main reaches the main server's side of the tunnel.
	Main func(ctx context.Context, network, address string) (net.Conn, error)
	// StateDir keeps the local test CA; certificates live on the main server.
	StateDir string
	ACMEMode string
	Email    string
	CA       string
	Log      *slog.Logger
}

// Node is what the public listeners serve.
type Node struct {
	// HTTPS serves :443 with TLS, HTTP serves :80 (challenges and redirect).
	HTTPS *http.Server
	HTTP  *http.Server
	// Run keeps what the edge knows of the main server's settings current and
	// sends the kept payment calls, until its context ends.
	Run func(context.Context)
	// Inbox counts the payment calls that are or were kept.
	Inbox func() creatorv1.EdgeInbox
}

// New builds the public side of an edge.
func New(o Options) (*Node, error) {
	control := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{DialContext: o.Main, IdleConnTimeout: time.Minute}}
	box, err := inbox.New(inbox.Options{Dir: filepath.Join(o.StateDir, "inbox"), Target: mainURL(tunnel.SubPort),
		Dial: o.Main, Log: o.Log})
	if err != nil {
		return nil, err
	}
	g := newGate(ask{client: control, base: mainURL(tunnel.ControlPort)})
	g.confirmed = box.Confirm
	certs, err := edgetls.New(edgetls.Options{
		CertDir: o.StateDir, Storage: certstore.NewClient(mainURL(tunnel.ControlPort), control),
		Mode: o.ACMEMode, Email: o.Email, CA: o.CA,
		Lookup: g, Log: o.Log,
	})
	if err != nil {
		return nil, err
	}
	https := server(forward(o.Main, box, o.Log))
	https.TLSConfig = certs.TLSConfig()
	run := func(ctx context.Context) {
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			box.Run(ctx)
		}()
		go func() {
			defer wg.Done()
			newWarmer(box.Confirmed, certs.Preload).run(ctx, warmEvery)
		}()
		g.learn(ctx, control, mainURL(tunnel.ControlPort), 30*time.Second, box.MainTakesPayments)
		wg.Wait()
	}
	return &Node{HTTPS: https, HTTP: server(certs.HTTPHandler(http.HandlerFunc(proxy.RedirectToHTTPS))),
		Run: run, Inbox: box.Snapshot}, nil
}

func mainURL(port int) string {
	return "http://" + netip.AddrPortFrom(tunnel.MainAddr, uint16(port)).String() //nolint:gosec // a constant port
}

func server(h http.Handler) *http.Server {
	return &http.Server{
		Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		IdleTimeout: 120 * time.Second, MaxHeaderBytes: 32 << 10,
		// Handshake errors name the client and are of no use in a log.
		ErrorLog: slog.NewLogLogger(slog.DiscardHandler, slog.LevelDebug),
	}
}

// forward passes a subscription request to the main server and refuses
// everything else here, so junk never enters the tunnel. The main server
// checks again: an edge is not trusted to have done it.
func forward(dial func(context.Context, string, string) (net.Conn, error), box *inbox.Inbox, log *slog.Logger) http.Handler {
	target, _ := url.Parse(mainURL(tunnel.SubPort))
	rp := &httputil.ReverseProxy{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				// A tunnel that is down would otherwise hold the client.
				ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				return dial(ctx, network, address)
			},
			MaxIdleConnsPerHost: 32, IdleConnTimeout: time.Minute, ResponseHeaderTimeout: 70 * time.Second,
		},
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			// Replaced, never appended to: what the client sent is not believed.
			if ip, _, err := net.SplitHostPort(pr.In.RemoteAddr); err == nil {
				pr.Out.Header.Set("X-Forwarded-For", ip)
			}
			pr.Out.Header.Set("X-Forwarded-Proto", "https")
			pr.Out.Header.Del(proxy.HeaderReceived) // only the edge may say it
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			// Not the error itself: it names addresses inside the tunnel.
			log.Warn("the main server does not answer", "host", r.Host, "port", strconv.Itoa(tunnel.SubPort),
				"timeout", errorsIsTimeout(err))
			proxy.Plain(w, http.StatusBadGateway, "Bad Gateway")
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !proxy.AllowedRequest(r) {
			proxy.Plain(w, http.StatusNotFound, "Not Found")
			return
		}
		if proxy.IsPay(r) {
			box.ServeHTTP(w, r)
			return
		}
		if proxy.IsUpload(r) {
			// A picture over a slow line needs longer than the server allows.
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadWait))
		}
		rp.ServeHTTP(w, r)
	})
}

// uploadWait is how long a customer gets to send a receipt.
const uploadWait = 2 * time.Minute

func errorsIsTimeout(err error) bool {
	t, ok := err.(interface{ Timeout() bool })
	return ok && t.Timeout()
}

// ask is the lookup an edge has: the certificate question, sent to the main
// server. It never routes.
type ask struct {
	client *http.Client
	base   string
}

func (a ask) Allow(ctx context.Context, host string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base+"/ask?domain="+url.QueryEscape(host), nil)
	if err != nil {
		return false, err
	}
	res, err := a.client.Do(req)
	if err != nil {
		return false, fmt.Errorf("ask the main server: %w", err)
	}
	_ = res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusForbidden:
		return false, nil
	}
	return false, fmt.Errorf("ask the main server: status %d", res.StatusCode)
}
