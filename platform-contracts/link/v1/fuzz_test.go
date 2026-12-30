package linkv1

import (
	"bytes"
	"testing"
)

func FuzzParseSubject(f *testing.F) {
	f.Add("svc.v1.link." + Address("a") + ".member-check")
	f.Add("svc.v1.link..")
	f.Fuzz(func(t *testing.T, s string) {
		addr, op, ok := ParseSubject(s)
		if ok && Subject(addr, op) != s {
			t.Fatalf("%q parsed to %q %q which builds %q", s, addr, op, Subject(addr, op))
		}
	})
}

func FuzzDecodeRequest(f *testing.F) {
	seed := NewRequest(addrA, addrB, 1, OpMemberCheck, "bot", []byte(`{}`), testNonce(), t0)
	signed, _ := seed.Sign(testKey)
	wire, _ := signed.Encode()
	f.Add(wire)
	f.Add([]byte(`{}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := DecodeRequest(data)
		if err != nil {
			return
		}
		again, err := r.Encode()
		if err != nil {
			t.Fatalf("decoded request does not encode: %v", err)
		}
		r2, err := DecodeRequest(again)
		if err != nil || !bytes.Equal(requestMAC(testKey, r), requestMAC(testKey, r2)) {
			t.Fatalf("re-decode differs: %v", err)
		}
	})
}

func FuzzDecodeReply(f *testing.F) {
	f.Add([]byte(`{"v":1}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		if p, err := DecodeReply(data); err == nil {
			if _, err := p.Encode(); err != nil {
				t.Fatalf("decoded reply does not encode: %v", err)
			}
		}
	})
}
