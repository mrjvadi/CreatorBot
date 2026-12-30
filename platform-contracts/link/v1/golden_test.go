package linkv1

import (
	"encoding/binary"
	"encoding/hex"
	"testing"
)

// These vectors pin the wire. If one changes, every deployed pair of bots
// stops understanding each other: change them only with a new version.
const (
	goldenAddress     = "5zzgf2q6lazvf3t2ygwjeeljqy"
	goldenBody        = `{"chat_id":-1001234567890,"user_id":42}`
	goldenRequestMAC  = "51f2238c98ce4477fa004e4a716171014b0ba0771cf74cc0d2d18b8a71581caa"
	goldenReplyMAC    = "f17e3d159583c796d00c3d7274052ae2b25e18ec7dc7b2c00b322d1a2eb2da46"
	goldenRequestWire = `{"v":1,"from":"5zzgf2q6lazvf3t2ygwjeeljqy","to":"ckqt3v4xc6cmkog7fw6xnslmou","key_id":7,"nonce":"oKGio6SlpqeoqaqrrK2urw","at":1700000000000,"op":"member.check","username":"my_uploader_bot","body":"eyJjaGF0X2lkIjotMTAwMTIzNDU2Nzg5MCwidXNlcl9pZCI6NDJ9","mac":"UfIjjJjORHf6AE5KcWFxAUsLoHcc90zA0tGLinFYHKo"}`
)

func TestGoldenAddress(t *testing.T) {
	if got := Address("instance-a"); got != goldenAddress {
		t.Fatalf("address changed: %s", got)
	}
}

func TestGoldenRequest(t *testing.T) {
	req := signedRequest(t)
	if string(req.Body) != goldenBody {
		t.Fatalf("body bytes changed: %s", req.Body)
	}
	if got := hex.EncodeToString(req.MAC); got != goldenRequestMAC {
		t.Fatalf("request MAC changed: %s", got)
	}
	wire, err := req.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if string(wire) != goldenRequestWire {
		t.Fatalf("request wire changed: %s", wire)
	}
}

func TestGoldenReply(t *testing.T) {
	req := signedRequest(t)
	if got := hex.EncodeToString(signedReply(t, req).MAC); got != goldenReplyMAC {
		t.Fatalf("reply MAC changed: %s", got)
	}
}

// TestRequestMACMatchesAnIndependentEncoding builds the MAC input by hand,
// byte by byte, so the canonical form is pinned by something other than the
// code that produces it.
func TestRequestMACMatchesAnIndependentEncoding(t *testing.T) {
	req := signedRequest(t)
	var in []byte
	field := func(b []byte) {
		in = binary.BigEndian.AppendUint32(in, uint32(len(b)))
		in = append(in, b...)
	}
	num := func(v int64) { field(binary.BigEndian.AppendUint64(nil, uint64(v))) }
	field([]byte("platform.link/v1/req"))
	num(1)
	field([]byte(req.From))
	field([]byte(req.To))
	num(7)
	field(req.Nonce)
	num(req.At)
	field([]byte(req.Op))
	field([]byte(req.Username))
	field(req.Body)
	if got := hex.EncodeToString(mac(testKey, in)); got != goldenRequestMAC {
		t.Fatalf("independent encoding gives %s", got)
	}
}
