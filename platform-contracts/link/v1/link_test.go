package linkv1

import (
	"bytes"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"
)

var (
	t0      = time.UnixMilli(1_700_000_000_000)
	testKey = func() Key {
		var k Key
		for i := range k {
			k[i] = byte(i)
		}
		return k
	}()
	otherKey = func() Key {
		k := testKey
		k[0] ^= 0xff
		return k
	}()
	addrA = Address("instance-a")
	addrB = Address("instance-b")
)

func testNonce() [NonceSize]byte {
	var n [NonceSize]byte
	for i := range n {
		n[i] = byte(0xa0 + i)
	}
	return n
}

func signedRequest(t *testing.T) Request {
	t.Helper()
	body, err := EncodeBody(CheckBody{ChatID: -1001234567890, UserID: 42})
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRequest(addrA, addrB, 7, OpMemberCheck, "my_uploader_bot", body, testNonce(), t0).Sign(testKey)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func signedReply(t *testing.T, req Request) Reply {
	t.Helper()
	body, err := EncodeBody(CheckResult{State: StateMember, Pass: true, CheckedAt: t0.UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewReply(req, true, "", "member_bot", body, t0).Sign(testKey, req)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestARequestSurvivesTheWireAndVerifies(t *testing.T) {
	req := signedRequest(t)
	wire, err := req.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeRequest(wire)
	if err != nil {
		t.Fatal(err)
	}
	if err := got.Verify(req.Subject(), addrB, testKey, t0); err != nil {
		t.Fatalf("verify: %v", err)
	}
	var body CheckBody
	if err := DecodeBody(got.Body, &body); err != nil || body.Validate() != nil {
		t.Fatalf("body: %v %v", err, body.Validate())
	}
}

func TestAReplySurvivesTheWireAndVerifies(t *testing.T) {
	req := signedRequest(t)
	wire, err := signedReply(t, req).Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeReply(wire)
	if err != nil {
		t.Fatal(err)
	}
	if err := got.Verify(req, testKey, t0); err != nil {
		t.Fatalf("verify: %v", err)
	}
}

func TestEveryRequestFieldIsCoveredByTheMAC(t *testing.T) {
	other := Address("someone-else")
	tampers := map[string]func(*Request){
		"from":     func(r *Request) { r.From = other },
		"to":       func(r *Request) { r.To = other },
		"key_id":   func(r *Request) { r.KeyID++ },
		"nonce":    func(r *Request) { r.Nonce = append(Blob{}, r.Nonce...); r.Nonce[0] ^= 1 },
		"at":       func(r *Request) { r.At++ },
		"op":       func(r *Request) { r.Op = OpMemberChannels },
		"username": func(r *Request) { r.Username = "evil_bot" },
		"body":     func(r *Request) { r.Body = append(Blob{}, r.Body...); r.Body[0] ^= 1 },
		"mac":      func(r *Request) { r.MAC = append(Blob{}, r.MAC...); r.MAC[0] ^= 1 },
	}
	for name, tamper := range tampers {
		t.Run(name, func(t *testing.T) {
			req := signedRequest(t)
			tamper(&req)
			// The subject follows the tampered fields so only the MAC can object.
			if err := req.Verify(req.Subject(), req.To, testKey, t0); err == nil {
				t.Fatal("a changed field was accepted")
			}
		})
	}
}

func TestEveryReplyFieldIsCoveredByTheMAC(t *testing.T) {
	tampers := map[string]func(*Reply){
		"at":       func(p *Reply) { p.At++ },
		"ok":       func(p *Reply) { p.OK = !p.OK },
		"code":     func(p *Reply) { p.Code = "x" },
		"username": func(p *Reply) { p.Username = "evil_bot" },
		"body":     func(p *Reply) { p.Body = append(Blob{}, p.Body...); p.Body[0] ^= 1 },
		"mac":      func(p *Reply) { p.MAC = append(Blob{}, p.MAC...); p.MAC[0] ^= 1 },
	}
	for name, tamper := range tampers {
		t.Run(name, func(t *testing.T) {
			req := signedRequest(t)
			p := signedReply(t, req)
			tamper(&p)
			if err := p.Verify(req, testKey, t0); err == nil {
				t.Fatal("a changed field was accepted")
			}
		})
	}
}

func TestAReplyIsBoundToTheRequestItAnswers(t *testing.T) {
	req := signedRequest(t)
	p := signedReply(t, req)
	variants := map[string]func(Request) Request{
		"nonce": func(r Request) Request { r.Nonce = append(Blob{}, r.Nonce...); r.Nonce[3] ^= 1; return r },
		"op":    func(r Request) Request { r.Op = OpMemberChannels; return r },
		"to":    func(r Request) Request { r.To = Address("third"); return r },
		"from":  func(r Request) Request { r.From = Address("third"); return r },
		"key":   func(r Request) Request { r.KeyID++; return r },
	}
	for name, v := range variants {
		if err := p.Verify(v(req), testKey, t0); err == nil {
			t.Errorf("%s: a reply for another request was believed", name)
		}
	}
	other := req
	other.Nonce = bytes.Repeat([]byte{9}, NonceSize)
	if err := p.Verify(other, testKey, t0); !errors.Is(err, ErrNonceMismatch) {
		t.Fatalf("reply to another nonce: %v", err)
	}
}

func TestARequestMACIsNotAValidReplyMACAndViceVersa(t *testing.T) {
	req := signedRequest(t)
	p := signedReply(t, req)
	asReply := p
	asReply.MAC = req.MAC
	if err := asReply.Verify(req, testKey, t0); err == nil {
		t.Fatal("a request MAC passed as a reply MAC")
	}
	asRequest := req
	asRequest.MAC = p.MAC
	if err := asRequest.Verify(req.Subject(), addrB, testKey, t0); err == nil {
		t.Fatal("a reply MAC passed as a request MAC")
	}
}

func TestAWrongKeyIsRefused(t *testing.T) {
	req := signedRequest(t)
	if err := req.Verify(req.Subject(), addrB, otherKey, t0); !errors.Is(err, ErrBadMAC) {
		t.Fatalf("request under another key: %v", err)
	}
	if err := signedReply(t, req).Verify(req, otherKey, t0); !errors.Is(err, ErrBadMAC) {
		t.Fatalf("reply under another key: %v", err)
	}
}

func TestARequestForAnotherBotOrSubjectIsRefused(t *testing.T) {
	req := signedRequest(t)
	if err := req.Verify(req.Subject(), addrA, testKey, t0); !errors.Is(err, ErrWrongTarget) {
		t.Fatalf("addressed to someone else: %v", err)
	}
	other := Subject(addrB, OpMemberChannels)
	if err := req.Verify(other, addrB, testKey, t0); !errors.Is(err, ErrWrongTarget) {
		t.Fatalf("subject names another op: %v", err)
	}
}

func TestSkewEdges(t *testing.T) {
	req := signedRequest(t)
	p := signedReply(t, req)
	cases := []struct {
		name string
		now  time.Time
		ok   bool
	}{
		{"exactly +2m", t0.Add(MaxSkew), true},
		{"exactly -2m", t0.Add(-MaxSkew), true},
		{"+2m 1ms", t0.Add(MaxSkew + time.Millisecond), false},
		{"-2m 1ms", t0.Add(-MaxSkew - time.Millisecond), false},
	}
	for _, c := range cases {
		e1 := req.Verify(req.Subject(), addrB, testKey, c.now)
		e2 := p.Verify(req, testKey, c.now)
		if (e1 == nil) != c.ok || (e2 == nil) != c.ok {
			t.Errorf("%s: request %v reply %v, want ok=%v", c.name, e1, e2, c.ok)
		}
		if !c.ok && (!errors.Is(e1, ErrSkew) || !errors.Is(e2, ErrSkew)) {
			t.Errorf("%s: want ErrSkew, got %v / %v", c.name, e1, e2)
		}
	}
}

func TestOversizedBodiesAreRefusedEverywhere(t *testing.T) {
	big := bytes.Repeat([]byte{'a'}, MaxBody+1)
	r := NewRequest(addrA, addrB, 1, OpMemberCheck, "x", big, testNonce(), t0)
	if _, err := r.Sign(testKey); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("sign: %v", err)
	}
	if _, err := EncodeBody(map[string]string{"a": string(big)}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("encode body: %v", err)
	}
	if _, err := DecodeRequest(bytes.Repeat([]byte{' '}, MaxWire+1)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("decode: %v", err)
	}
	ok := NewRequest(addrA, addrB, 1, OpMemberCheck, "x", big[:MaxBody], testNonce(), t0)
	if _, err := ok.Sign(testKey); err != nil {
		t.Fatalf("a body of exactly MaxBody: %v", err)
	}
}

func TestTheParserIsStrict(t *testing.T) {
	good, err := signedRequest(t).Encode()
	if err != nil {
		t.Fatal(err)
	}
	bad := map[string]string{
		"trailing data":  string(good) + "{}",
		"unknown field":  strings.Replace(string(good), `{"v":1`, `{"v":1,"x":1`, 1),
		"padded base64":  strings.Replace(string(good), `"nonce":"`, `"nonce":"=`, 1),
		"std alphabet":   strings.Replace(string(good), `"mac":"`, `"mac":"+/`, 1),
		"null blob":      strings.Replace(string(good), `"body":"`, `"body":null,"x":"`, 1),
		"wrong version":  strings.Replace(string(good), `"v":1`, `"v":2`, 1),
		"not an object":  `[]`,
		"empty":          ``,
		"truncated":      string(good[:len(good)-3]),
		"newline inside": strings.Replace(string(good), `"nonce":"`, `"nonce":"\n`, 1),
	}
	for name, in := range bad {
		if _, err := DecodeRequest([]byte(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSubjectsRoundTripAndRefuseAnythingElse(t *testing.T) {
	s := Subject(addrB, OpMemberCheck)
	if s != "svc.v1.link."+addrB+".member-check" {
		t.Fatalf("subject %q", s)
	}
	a, op, ok := ParseSubject(s)
	if !ok || a != addrB || op != OpMemberCheck {
		t.Fatalf("parse: %q %q %v", a, op, ok)
	}
	for _, bad := range []string{
		"", "svc.v1.link", "svc.v1.link.x.member-check", "svc.v1.link." + addrB, "svc.v1.link." + addrB + ".a.b",
		"svc.v1.link." + addrB + ".", "svc.v1.link." + addrB + ".-a", "svc.v1.link." + addrB + ".a--b",
		"svc.v1.link." + strings.ToUpper(addrB) + ".member-check", "svc.v1.member." + addrB + ".x", "svc.v1.link.>",
	} {
		if _, _, ok := ParseSubject(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
	if Subject("short", OpMemberCheck) != "" || Subject(addrB, "Bad.Op") != "" {
		t.Error("an invalid address or op produced a subject")
	}
}

func TestAddressesAreStableAndDistinct(t *testing.T) {
	x := "x"
	first, second := Address(x), Address(x)
	if first != second || Address("x") == Address("y") {
		t.Fatal("address is not a function of the instance id")
	}
	if !ValidAddress(Address("anything")) {
		t.Fatal("own address invalid")
	}
}

func TestKeysDoNotPrintAndRoundTrip(t *testing.T) {
	k, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	enc := EncodeKey(k)
	if got, err := ParseKey(enc); err != nil || got != k {
		t.Fatalf("round trip: %v", err)
	}
	for _, s := range []string{k.String(), k.GoString()} {
		if strings.Contains(s, enc) || strings.Contains(s, hex.EncodeToString(k[:])) {
			t.Fatal("key leaks through a formatter")
		}
	}
	if _, err := ParseKey(enc + "="); err == nil {
		t.Fatal("padded key accepted")
	}
	if _, err := ParseKey(enc[:10]); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestBodiesRefuseWhatCouldLetSomeonePassWrongly(t *testing.T) {
	for _, b := range []CheckBody{{0, 1}, {5, 1}, {-100, 0}, {-100, -1}} {
		if b.Validate() == nil {
			t.Errorf("%+v accepted", b)
		}
	}
	for _, r := range []CheckResult{{State: StateUnknown, Pass: true}, {State: StateAbsent, Pass: true}, {State: "weird"}} {
		if r.Validate() == nil {
			t.Errorf("%+v accepted", r)
		}
	}
	for _, r := range []CheckResult{{State: StateMember, Pass: true}, {State: StateRequested}, {State: StateUnknown}} {
		if err := r.Validate(); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	var out CheckResult
	if err := DecodeBody([]byte(`{"state":"member"}{}`), &out); err == nil {
		t.Error("data after a body accepted")
	}
}
