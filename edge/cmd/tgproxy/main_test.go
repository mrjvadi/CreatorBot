package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOnlyTheTelegramHostGetsATunnel(t *testing.T) {
	allowed, err := target("")
	if err != nil || allowed != "api.telegram.org:443" {
		t.Fatal(allowed, err)
	}
	if _, err := target("http://local:8081"); err == nil {
		t.Fatal("a plain base was accepted")
	}
	dialled := ""
	srv := httptest.NewServer(handler(allowed, func(_ context.Context, a string) (net.Conn, error) {
		dialled = a
		here, there := net.Pipe()
		go func() { _, _ = io.WriteString(there, "hello\n"); _ = there.Close() }()
		return here, nil
	}))
	defer srv.Close()
	for _, c := range []struct {
		request string
		want    int
	}{
		{"CONNECT example.com:443", 403}, {"CONNECT api.telegram.org:80", 403}, {"CONNECT 169.254.169.254:80", 403},
		{"GET http://example.com/", 403}, {"CONNECT api.telegram.org:443", 200},
	} {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(conn, "%s HTTP/1.1\r\nHost: x\r\n\r\n", c.request)
		br := bufio.NewReader(conn)
		res, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
		if err != nil || res.StatusCode != c.want {
			t.Fatalf("%s: %v %v", c.request, res, err)
		}
		if c.want == 200 {
			if line, _ := br.ReadString('\n'); line != "hello\n" || dialled != allowed {
				t.Fatalf("tunnel: %q to %q", line, dialled)
			}
		}
		_ = conn.Close()
	}
}
