// Package tonaddr validates a TON user-friendly address with no network.
//
// A withdrawal to a wrong address burns money, so the wallet checks everything
// that can be checked offline before it holds a cent: the length, the base64
// alphabet, the CRC16 over the first 34 bytes, the tag byte and the workchain.
// It cannot check that anyone controls the address; that is the operator's
// judgement when approving.
//
// Layout of the 36 decoded bytes (TON docs, "Smart contract addresses"):
//
//	[0]      tag: 0x11 bounceable, 0x51 non-bounceable; | 0x80 = testnet only
//	[1]      workchain: 0x00 basechain, 0xFF masterchain
//	[2:34]   account hash
//	[34:36]  CRC16-XMODEM of bytes [0:34], big endian
//
// Source: https://docs.ton.org/learn/overviews/addresses
package tonaddr

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// Address is a validated mainnet basechain address.
type Address struct {
	Bounceable bool
	Hash       [32]byte
}

// Errors, so a caller can tell the cases apart in a log without parsing text.
var (
	ErrLength    = errors.New("tonaddr: a user-friendly address is 48 base64 characters")
	ErrAlphabet  = errors.New("tonaddr: not valid base64")
	ErrChecksum  = errors.New("tonaddr: checksum does not match")
	ErrTag       = errors.New("tonaddr: unknown address tag")
	ErrTestnet   = errors.New("tonaddr: testnet-only address")
	ErrWorkchain = errors.New("tonaddr: only the basechain (workchain 0) is accepted")
)

// Parse validates s. Surrounding whitespace is ignored; anything else odd is
// refused. Both base64 alphabets are accepted (the standard "+/" and the URL
// "-_"), but not mixed in one string. The raw "0:abc..." form is refused: it
// carries no checksum.
func Parse(s string) (Address, error) {
	s = strings.TrimSpace(s)
	if len(s) != 48 {
		return Address{}, ErrLength
	}
	hasStd := strings.ContainsAny(s, "+/")
	hasURL := strings.ContainsAny(s, "-_")
	var (
		b   []byte
		err error
	)
	switch {
	case hasStd && hasURL:
		return Address{}, ErrAlphabet
	case hasURL:
		b, err = base64.URLEncoding.DecodeString(s)
	default:
		b, err = base64.StdEncoding.DecodeString(s)
	}
	if err != nil || len(b) != 36 {
		return Address{}, ErrAlphabet
	}
	if crc16(b[:34]) != binary.BigEndian.Uint16(b[34:]) {
		return Address{}, ErrChecksum
	}
	if b[0]&0x80 != 0 {
		return Address{}, ErrTestnet
	}
	var bounceable bool
	switch b[0] {
	case 0x11:
		bounceable = true
	case 0x51:
	default:
		return Address{}, fmt.Errorf("%w: 0x%02x", ErrTag, b[0])
	}
	if b[1] != 0x00 {
		return Address{}, ErrWorkchain
	}
	a := Address{Bounceable: bounceable}
	copy(a.Hash[:], b[2:34])
	return a, nil
}

// crc16 is CRC-16/XMODEM: polynomial 0x1021, initial value 0, no reflection.
func crc16(data []byte) uint16 {
	var crc uint16
	for _, d := range data {
		crc ^= uint16(d) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}
