package linkv1

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
)

// Domain tags keep a request's MAC from being a valid reply MAC and the other
// way round, even under the same key.
const (
	domainRequest = "platform.link/v1/req"
	domainReply   = "platform.link/v1/rep"
)

// canon builds the MAC input. Every field is written as a 4-byte big-endian
// length and the bytes, so no two different field lists give one input
// ("ab","c" never equals "a","bc"). Numbers are 8 bytes inside a field.
type canon struct{ b []byte }

func (c *canon) bytes(f []byte) *canon {
	c.b = binary.BigEndian.AppendUint32(c.b, uint32(len(f))) // #nosec G115 -- every field is bounded far below 4 GiB
	c.b = append(c.b, f...)
	return c
}

func (c *canon) str(s string) *canon { return c.bytes([]byte(s)) }

// num writes a non-negative number (validate has refused any other).
func (c *canon) num(v int64) *canon {
	return c.bytes(binary.BigEndian.AppendUint64(nil, uint64(v))) // #nosec G115 -- v >= 0
}

func (c *canon) flag(v bool) *canon {
	if v {
		return c.num(1)
	}
	return c.num(0)
}

func mac(key Key, input []byte) []byte {
	h := hmac.New(sha256.New, key[:])
	h.Write(input)
	return h.Sum(nil)
}

// requestMAC covers every field of the request except the MAC.
func requestMAC(key Key, r Request) []byte {
	c := (&canon{}).str(domainRequest).num(int64(r.V)).
		str(r.From).str(r.To).num(int64(r.KeyID)).
		bytes(r.Nonce).num(r.At).str(r.Op).str(r.Username).bytes(r.Body)
	return mac(key, c.b)
}

// replyMAC covers the reply and the request it answers: the request's
// addresses, key id, op and nonce are known to both sides without being on the
// reply, and binding them stops a reply for one request being passed off as
// the answer to another.
func replyMAC(key Key, req Request, p Reply) []byte {
	c := (&canon{}).str(domainReply).num(int64(p.V)).
		str(req.From).str(req.To).num(int64(req.KeyID)).str(req.Op).
		bytes(req.Nonce).num(p.At).flag(p.OK).str(p.Code).str(p.Username).bytes(p.Body)
	return mac(key, c.b)
}
