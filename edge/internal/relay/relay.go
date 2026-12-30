// Package relay answers a CONNECT request: it joins the client to a connection
// already made, within an idle and a total time limit.
package relay

import (
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

// Limits bound one tunnel.
type Limits struct {
	// Idle closes a tunnel nothing moves through; Max closes it regardless.
	Idle, Max time.Duration
	// Count is called with the bytes moved, in either direction; false closes
	// the tunnel. It may be nil.
	Count func(n int) bool
}

// Panels keep connections open between calls, but not for long.
const (
	DefaultIdle = 60 * time.Second
	DefaultMax  = 5 * time.Minute
)

// Serve takes over the client's connection, answers that the tunnel is open
// and copies both ways until either side ends or a limit is reached. fromUp
// holds what was already read from upstream. upstream is closed on return.
func Serve(w http.ResponseWriter, upstream net.Conn, fromUp io.Reader, l Limits) {
	defer func() { _ = upstream.Close() }()
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "unsupported", http.StatusInternalServerError)
		return
	}
	client, buffered, err := hj.Hijack()
	if err != nil {
		return
	}
	defer func() { _ = client.Close() }()
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	if fromUp == nil {
		fromUp = upstream
	}
	t := &tunnel{limits: l, client: client, upstream: upstream, end: time.Now().Add(l.Max)}
	t.touch()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		t.copy(upstream, buffered)
	}()
	t.copy(client, fromUp)
	wg.Wait()
}

type tunnel struct {
	limits           Limits
	client, upstream net.Conn
	end              time.Time
}

// touch pushes the idle deadline of both ends on, never past the total one.
func (t *tunnel) touch() {
	d := time.Now().Add(t.limits.Idle)
	if d.After(t.end) {
		d = t.end
	}
	_ = t.client.SetDeadline(d)
	_ = t.upstream.SetDeadline(d)
}

// copy moves one direction; when it ends both connections are closed, which
// ends the other.
func (t *tunnel) copy(to net.Conn, from io.Reader) {
	buf := make([]byte, 32<<10)
	for {
		n, err := from.Read(buf)
		if n > 0 {
			if t.limits.Count != nil && !t.limits.Count(n) {
				break
			}
			if _, werr := to.Write(buf[:n]); werr != nil {
				break
			}
			t.touch()
		}
		if err != nil {
			break
		}
	}
	_ = t.client.Close()
	_ = t.upstream.Close()
}
