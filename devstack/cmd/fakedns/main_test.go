package main

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func query(t *testing.T, z zone, name string, typ dnsmessage.Type) dnsmessage.Message {
	t.Helper()
	n := dnsmessage.MustNewName(name)
	req, err := (&dnsmessage.Message{
		Header:    dnsmessage.Header{ID: 7},
		Questions: []dnsmessage.Question{{Name: n, Type: typ, Class: dnsmessage.ClassINET}},
	}).Pack()
	if err != nil {
		t.Fatal(err)
	}
	out, err := answer(z, req)
	if err != nil {
		t.Fatal(err)
	}
	var m dnsmessage.Message
	if err := m.Unpack(out); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestZone(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "z.json")
	os.WriteFile(p, []byte(`{"txt":{"_pv.Shop.test":["pv1-x"]},"cname":{"shop.test":"edge.bots.test"},"a":{"edge.bots.test":["10.0.0.3"]}}`), 0o644)
	z := loadZone(p)

	if m := query(t, z, "nope.test.", dnsmessage.TypeA); m.RCode != dnsmessage.RCodeNameError {
		t.Fatalf("unknown: rcode %v", m.RCode)
	}
	m := query(t, z, "_pv.shop.test.", dnsmessage.TypeTXT)
	if len(m.Answers) != 1 || m.Answers[0].Body.(*dnsmessage.TXTResource).TXT[0] != "pv1-x" {
		t.Fatalf("txt: %+v", m.Answers)
	}
	m = query(t, z, "shop.test.", dnsmessage.TypeCNAME)
	if len(m.Answers) != 1 || m.Answers[0].Body.(*dnsmessage.CNAMEResource).CNAME.String() != "edge.bots.test." {
		t.Fatalf("cname: %+v", m.Answers)
	}
	m = query(t, z, "shop.test.", dnsmessage.TypeA) // CNAME + target's A
	if len(m.Answers) != 2 {
		t.Fatalf("a via cname: %+v", m.Answers)
	}
	m = query(t, z, "edge.bots.test.", dnsmessage.TypeA)
	if len(m.Answers) != 1 || m.Answers[0].Body.(*dnsmessage.AResource).A != [4]byte{10, 0, 0, 3} {
		t.Fatalf("a: %+v", m.Answers)
	}
	m = query(t, z, "edge.bots.test.", dnsmessage.TypeTXT) // exists, wrong type
	if m.RCode != dnsmessage.RCodeSuccess || len(m.Answers) != 0 {
		t.Fatalf("nodata: %+v", m)
	}
	// Re-read: removing the CNAME takes effect.
	os.WriteFile(p, []byte(`{}`), 0o644)
	if m := query(t, loadZone(p), "shop.test.", dnsmessage.TypeCNAME); m.RCode != dnsmessage.RCodeNameError {
		t.Fatalf("after rewrite: %v", m.RCode)
	}
}
