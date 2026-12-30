package tonaddr

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

// build assembles an address from its parts, with a correct checksum unless
// the caller then damages it.
func build(tag, wc byte, hash [32]byte) []byte {
	b := make([]byte, 36)
	b[0], b[1] = tag, wc
	copy(b[2:34], hash[:])
	binary.BigEndian.PutUint16(b[34:], crc16(b[:34]))
	return b
}

func std(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
func url(b []byte) string { return base64.URLEncoding.EncodeToString(b) }

// Known-good vectors published in the TON documentation (the same account in
// its bounceable and non-bounceable forms). A checksum that passes by chance
// has probability 1/65536, so these also validate the CRC16 implementation
// itself, which a test built from our own encoder cannot.
const (
	docBounceable    = "EQCD39VS5jcptHL8vMjEXrzGaRcCVYto7HUn4bpAOg8xqB2N"
	docNonBounceable = "UQCD39VS5jcptHL8vMjEXrzGaRcCVYto7HUn4bpAOg8xqEBI"
	docRawHash       = "83dfd552e63729b472fcbcc8c45ebcc6691702558b68ec7527e1ba403a0f31a8"
	zeroAddress      = "EQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAM9c"
)

func TestKnownGoodAddressesParse(t *testing.T) {
	for name, tc := range map[string]struct {
		in         string
		bounceable bool
		hash       string
	}{
		"docs bounceable":     {docBounceable, true, docRawHash},
		"docs non-bounceable": {docNonBounceable, false, docRawHash},
		"all-zero account":    {zeroAddress, true, strings.Repeat("00", 32)},
	} {
		a, err := Parse(tc.in)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if a.Bounceable != tc.bounceable || hex.EncodeToString(a.Hash[:]) != tc.hash {
			t.Errorf("%s: parsed %+v", name, a)
		}
	}
}

func TestBothBase64AlphabetsAndSurroundingSpaceAreAccepted(t *testing.T) {
	var h [32]byte
	for i := range h {
		h[i] = 0xfb // base64 of 0xfb.. uses '+' and '/' in std, '-' and '_' in url
	}
	b := build(0x11, 0, h)
	if !strings.ContainsAny(std(b), "+/") || !strings.ContainsAny(url(b), "-_") {
		t.Fatal("fixture does not exercise the alphabets")
	}
	for name, in := range map[string]string{"std": std(b), "url": url(b), "padded": "  " + std(b) + "\n"} {
		a, err := Parse(in)
		if err != nil || a.Hash != h {
			t.Errorf("%s: %+v %v", name, a, err)
		}
	}
}

func TestEveryCorruptionIsRefused(t *testing.T) {
	var h [32]byte
	for i := range h {
		h[i] = byte(i + 1)
	}
	good := build(0x51, 0, h)

	// Flip each character of the string in turn: any single-character
	// corruption must be caught (CRC16 detects every single-byte error).
	s := url(good)
	for i := 0; i < len(s); i++ {
		alt := byte('A')
		if s[i] == 'A' {
			alt = 'B'
		}
		bad := s[:i] + string(alt) + s[i+1:]
		if _, err := Parse(bad); err == nil {
			t.Errorf("a one-character corruption at %d was accepted: %s", i, bad)
		}
	}

	// A damaged checksum on otherwise valid contents.
	bc := append([]byte{}, good...)
	bc[35] ^= 0x01
	if _, err := Parse(url(bc)); !errors.Is(err, ErrChecksum) {
		t.Errorf("bad checksum: %v", err)
	}
}

func TestStructuralRejections(t *testing.T) {
	var h [32]byte
	h[0] = 7
	for name, tc := range map[string]struct {
		in   string
		want error
	}{
		"testnet bounceable":     {url(build(0x91, 0, h)), ErrTestnet},
		"testnet non-bounceable": {url(build(0xD1, 0, h)), ErrTestnet},
		"unknown tag":            {url(build(0x12, 0, h)), ErrTag},
		"masterchain":            {url(build(0x11, 0xFF, h)), ErrWorkchain},
		"workchain 1":            {url(build(0x11, 1, h)), ErrWorkchain},
		"empty":                  {"", ErrLength},
		"too short":              {docBounceable[:47], ErrLength},
		"too long":               {docBounceable + "A", ErrLength},
		"raw form":               {"0:" + docRawHash, ErrLength},
		"not base64":             {strings.Repeat("!", 48), ErrAlphabet},
		"mixed alphabets":        {"EQ+" + docBounceable[3:20] + "-" + docBounceable[21:], ErrAlphabet},
	} {
		if _, err := Parse(tc.in); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
	}
}

func TestChecksumIsCRC16XMODEM(t *testing.T) {
	// The standard check value of CRC-16/XMODEM for "123456789" is 0x31C3.
	if got := crc16([]byte("123456789")); got != 0x31C3 {
		t.Fatalf("crc16 = %#04x, want 0x31c3", got)
	}
}
