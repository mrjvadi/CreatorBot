//go:build netproof

// Command probe runs inside the test containers of netproof: "serve" plays a
// platform service, "try" plays an instance and reports what it can reach.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"github.com/mrjvadi/platform-sdk-go/netguard"
)

const wait = 3 * time.Second

func main() {
	switch os.Args[1] {
	case "serve": // serve <open address> <guarded address> <restricted subnet>
		go serve(os.Args[2], "")
		serve(os.Args[3], os.Args[4])
	case "try": // try tcp:<address>|dns:<server>/<name>|ip:<name>...
		out := map[string]string{"ipv6": globalIPv6()}
		for _, what := range os.Args[2:] {
			out[what] = try(what)
		}
		_ = json.NewEncoder(os.Stdout).Encode(out)
	}
}

func serve(address, refuse string) {
	ln, err := net.Listen("tcp", address)
	if err == nil {
		ln, err = netguard.RefuseOn(ln, refuse)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		_, _ = io.WriteString(c, "hello")
		_ = c.Close()
	}
}

// try answers "hello" for a service that spoke, else why not.
func try(what string) string {
	switch {
	case len(what) > 4 && what[:4] == "tcp:":
		c, err := net.DialTimeout("tcp", what[4:], wait)
		if err != nil {
			return "unreachable"
		}
		defer func() { _ = c.Close() }()
		_ = c.SetDeadline(time.Now().Add(wait))
		got, _ := io.ReadAll(io.LimitReader(c, 5))
		if string(got) == "hello" {
			return "hello"
		}
		return "connected, told nothing"
	case len(what) > 3 && what[:3] == "ip:":
		if _, err := net.LookupIP(what[3:]); err != nil {
			return "unresolved"
		}
		return "resolved"
	case len(what) > 4 && what[:4] == "dns:":
		return askDNS(what[4:])
	}
	return "unknown"
}

// askDNS sends one raw query for the root's name servers over UDP.
func askDNS(server string) string {
	c, err := net.DialTimeout("udp", server, wait)
	if err != nil {
		return "unreachable"
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(wait))
	query := []byte{0x12, 0x34, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 1}
	if _, err := c.Write(query); err != nil {
		return "unreachable"
	}
	reply := make([]byte, 512)
	if n, err := c.Read(reply); err != nil || n < 12 {
		return "unreachable"
	}
	// The engine's own resolver is always there; what matters is whether it
	// gets an answer from outside: a failure code and no records says no.
	if code, records := reply[3]&0x0f, int(reply[6])<<8|int(reply[7]); code != 0 || records == 0 {
		return fmt.Sprintf("refused (code %d)", code)
	}
	return "answered"
}

// globalIPv6 lists the container's IPv6 addresses other than loopback and
// link-local.
func globalIPv6() string {
	addrs, _ := net.InterfaceAddrs()
	found := ""
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() == nil && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			found += n.IP.String() + " "
		}
	}
	return found
}
