package linkv1

import (
	"crypto/sha256"
	"encoding/base32"
	"strings"
)

func addressEnc() *base32.Encoding { return base32.StdEncoding.WithPadding(base32.NoPadding) }

const addressDomain = "platform.link/v1\x00"

// Address is the public, stable name of a bot instance on the link bus: the
// first 16 bytes of SHA-256 over a domain tag and the instance id, in lower
// base32. It is not secret and does not change when the bot's token is
// replaced.
func Address(instanceID string) string {
	sum := sha256.Sum256([]byte(addressDomain + instanceID))
	return strings.ToLower(addressEnc().EncodeToString(sum[:16]))
}

// ValidAddress reports whether s has the shape of an address.
func ValidAddress(s string) bool {
	if len(s) != AddressLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '2' && c <= '7') {
			return false
		}
	}
	return true
}

// ValidOp reports whether op is a dotted lower-case name such as "member.check".
func ValidOp(op string) bool {
	if op == "" || len(op) > MaxOp {
		return false
	}
	segment := 0
	for i := 0; i < len(op); i++ {
		c := op[i]
		switch {
		case c >= 'a' && c <= 'z' || c >= '0' && c <= '9':
			segment++
		case c == '.' && segment > 0 && i < len(op)-1:
			segment = 0
		default:
			return false
		}
	}
	return true
}

// Subject is where a request for op to address goes. It returns "" for an
// address or op that is not valid, which no subscription matches.
func Subject(address, op string) string {
	if !ValidAddress(address) || !ValidOp(op) {
		return ""
	}
	return SubjPrefix + "." + address + "." + strings.ReplaceAll(op, ".", "-")
}

// ParseSubject is the inverse of Subject.
func ParseSubject(subject string) (address, op string, ok bool) {
	rest, found := strings.CutPrefix(subject, SubjPrefix+".")
	if !found {
		return "", "", false
	}
	address, dashed, found := strings.Cut(rest, ".")
	if !found || strings.Contains(dashed, ".") {
		return "", "", false
	}
	op = strings.ReplaceAll(dashed, "-", ".")
	if !ValidAddress(address) || !ValidOp(op) {
		return "", "", false
	}
	return address, op, true
}
