// fakedns is a tiny authoritative DNS server for the dev stack's tests ONLY.
// It answers TXT, CNAME and A from a JSON zone file that is re-read on every
// request, so a test driver can change DNS while the stack runs. A name that is
// in no record is NXDOMAIN; a name that exists but not for the asked type is
// NOERROR with no answer. There is no recursion, no cache, no DNSSEC.
//
// Zone file:
//
//	{"txt":{"_platform-verify.shop.customer.test":["pv1-..."]},
//	 "cname":{"shop.customer.test":"edge.bots.test"},
//	 "a":{"edge.bots.test":["10.99.53.3"]}}
package main

import (
	"encoding/json"
	"log/slog"
	"net"
	"os"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

type zone struct {
	TXT   map[string][]string `json:"txt"`
	CNAME map[string]string   `json:"cname"`
	A     map[string][]string `json:"a"`
}

func norm(n string) string { return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(n), ".")) }

// loadZone reads the file. A missing or broken file is an empty zone, so the
// answer is NXDOMAIN rather than a crash.
func loadZone(path string) zone {
	var z zone
	raw, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(raw, &z)
	}
	if err != nil {
		slog.Warn("zone unreadable, serving empty", "err", err)
		z = zone{}
	}
	n := zone{TXT: map[string][]string{}, CNAME: map[string]string{}, A: map[string][]string{}}
	for k, v := range z.TXT {
		n.TXT[norm(k)] = v
	}
	for k, v := range z.CNAME {
		n.CNAME[norm(k)] = norm(v)
	}
	for k, v := range z.A {
		n.A[norm(k)] = v
	}
	return n
}

// answer builds the reply to one query packet.
func answer(z zone, req []byte) ([]byte, error) {
	var p dnsmessage.Parser
	h, err := p.Start(req)
	if err != nil {
		return nil, err
	}
	q, err := p.Question()
	if err != nil {
		return nil, err
	}
	name := norm(q.Name.String())
	resp := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: h.ID, Response: true, Authoritative: true, RecursionDesired: h.RecursionDesired, RCode: dnsmessage.RCodeSuccess},
		Questions: []dnsmessage.Question{q},
	}
	hdr := func(t dnsmessage.Type) dnsmessage.ResourceHeader {
		return dnsmessage.ResourceHeader{Name: q.Name, Type: t, Class: dnsmessage.ClassINET, TTL: 1}
	}
	target, hasCNAME := z.CNAME[name]
	txts, hasTXT := z.TXT[name]
	_, hasA := z.A[name]
	if !hasCNAME && !hasTXT && !hasA {
		resp.Header.RCode = dnsmessage.RCodeNameError
		return resp.Pack()
	}
	addA := func(owner string, hh dnsmessage.ResourceHeader) {
		for _, s := range z.A[owner] {
			ip := net.ParseIP(s).To4()
			if ip == nil {
				continue
			}
			var a [4]byte
			copy(a[:], ip)
			hh.Type = dnsmessage.TypeA
			resp.Answers = append(resp.Answers, dnsmessage.Resource{Header: hh, Body: &dnsmessage.AResource{A: a}})
		}
	}
	switch {
	case hasCNAME && q.Type != dnsmessage.TypeCNAME && (q.Type == dnsmessage.TypeA || q.Type == dnsmessage.TypeTXT || q.Type == dnsmessage.TypeAAAA):
		// A name with a CNAME answers every type with the CNAME (RFC 1034 3.6.2).
		tn, err := dnsmessage.NewName(target + ".")
		if err != nil {
			return nil, err
		}
		resp.Answers = append(resp.Answers, dnsmessage.Resource{Header: hdr(dnsmessage.TypeCNAME), Body: &dnsmessage.CNAMEResource{CNAME: tn}})
		if q.Type == dnsmessage.TypeA {
			th := hdr(dnsmessage.TypeA)
			th.Name = tn
			addA(target, th)
		}
	case q.Type == dnsmessage.TypeCNAME && hasCNAME:
		tn, err := dnsmessage.NewName(target + ".")
		if err != nil {
			return nil, err
		}
		resp.Answers = append(resp.Answers, dnsmessage.Resource{Header: hdr(dnsmessage.TypeCNAME), Body: &dnsmessage.CNAMEResource{CNAME: tn}})
	case q.Type == dnsmessage.TypeTXT && hasTXT:
		for _, t := range txts {
			resp.Answers = append(resp.Answers, dnsmessage.Resource{Header: hdr(dnsmessage.TypeTXT), Body: &dnsmessage.TXTResource{TXT: []string{t}}})
		}
	case q.Type == dnsmessage.TypeA && hasA:
		addA(name, hdr(dnsmessage.TypeA))
	}
	return resp.Pack()
}

func main() {
	path := os.Getenv("ZONE_FILE")
	if path == "" {
		path = "/dns/zone.json"
	}
	addr := os.Getenv("DNS_ADDR")
	if addr == "" {
		addr = ":53"
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	slog.SetDefault(log)
	pc, err := net.ListenPacket("udp", addr)
	if err != nil {
		log.Error("udp listen", "err", err)
		os.Exit(1)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Error("tcp listen", "err", err)
		os.Exit(1)
	}
	log.Info("fakedns (TEST ONLY) listening", "addr", addr, "zone", path)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveTCP(c, path)
		}
	}()
	buf := make([]byte, 1500)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			log.Error("udp read", "err", err)
			os.Exit(1)
		}
		req := append([]byte(nil), buf[:n]...)
		go func() {
			if out, err := answer(loadZone(path), req); err == nil {
				_, _ = pc.WriteTo(out, from)
			}
		}()
	}
}

func serveTCP(c net.Conn, path string) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	var l [2]byte
	for {
		if _, err := readFull(c, l[:]); err != nil {
			return
		}
		req := make([]byte, int(l[0])<<8|int(l[1]))
		if _, err := readFull(c, req); err != nil {
			return
		}
		out, err := answer(loadZone(path), req)
		if err != nil {
			return
		}
		if _, err := c.Write(append([]byte{byte(len(out) >> 8), byte(len(out))}, out...)); err != nil {
			return
		}
	}
}

func readFull(c net.Conn, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, err := c.Read(b[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}
