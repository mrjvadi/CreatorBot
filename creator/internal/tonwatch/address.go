// Package tonwatch turns TON transfers into approved top-ups.
//
// It reads the incoming transactions of one deposit address, matches each to a
// pending top-up by its text comment ("TP-<id>"), and asks the same approval
// path an operator uses to credit the wallet. See wallet/TONWATCH.md for the
// design and the sources behind it.
package tonwatch

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

// Address is a TON account: a workchain and a 256-bit hash. The user-friendly
// forms (EQ.., UQ.., kQ.., 0Q..) and the raw form ("0:<64 hex>") are the same
// account; comparing strings of different forms is a bug, so everything goes
// through this type.
type Address struct {
	Workchain int8
	Hash      [32]byte
	// Testnet is set only by a user-friendly address that carries the testnet
	// flag; a raw address says nothing about the network.
	Testnet bool
	// Friendly is true when the address was parsed from a user-friendly form.
	Friendly bool
}

// Raw is the canonical "wc:hex" form, lower case.
func (a Address) Raw() string {
	return strconv.Itoa(int(a.Workchain)) + ":" + hex.EncodeToString(a.Hash[:])
}

// Equal reports whether two addresses are the same account.
func (a Address) Equal(b Address) bool { return a.Workchain == b.Workchain && a.Hash == b.Hash }

// ParseAddress reads a raw or user-friendly address. A friendly address must
// carry a valid CRC16 and a known tag.
func ParseAddress(s string) (Address, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Address{}, fmt.Errorf("tonwatch: empty address")
	}
	if i := strings.IndexByte(s, ':'); i >= 0 {
		wc, err := strconv.ParseInt(s[:i], 10, 8)
		if err != nil || (wc != 0 && wc != -1) {
			return Address{}, fmt.Errorf("tonwatch: bad workchain in raw address")
		}
		h, err := hex.DecodeString(s[i+1:])
		if err != nil || len(h) != 32 {
			return Address{}, fmt.Errorf("tonwatch: raw address needs 64 hex digits")
		}
		a := Address{Workchain: int8(wc)}
		copy(a.Hash[:], h)
		return a, nil
	}
	if len(s) != 48 {
		return Address{}, fmt.Errorf("tonwatch: a user-friendly address is 48 characters")
	}
	var b []byte
	var err error
	if strings.ContainsAny(s, "-_") {
		b, err = base64.URLEncoding.DecodeString(s)
	} else {
		b, err = base64.StdEncoding.DecodeString(s)
		if err != nil {
			b, err = base64.URLEncoding.DecodeString(s)
		}
	}
	if err != nil || len(b) != 36 {
		return Address{}, fmt.Errorf("tonwatch: address is not valid base64")
	}
	if crc16(b[:34]) != binary.BigEndian.Uint16(b[34:]) {
		return Address{}, fmt.Errorf("tonwatch: address checksum does not match")
	}
	tag := b[0]
	testnet := tag&0x80 != 0
	switch tag &^ 0x80 {
	case 0x11, 0x51: // bounceable, non-bounceable
	default:
		return Address{}, fmt.Errorf("tonwatch: unknown address tag")
	}
	wc := int8(b[1])
	if wc != 0 && wc != -1 {
		return Address{}, fmt.Errorf("tonwatch: bad workchain in address")
	}
	a := Address{Workchain: wc, Testnet: testnet, Friendly: true}
	copy(a.Hash[:], b[2:34])
	return a, nil
}

// Friendly renders a user-friendly, non-bounceable, url-safe address. Used by
// tests and the dev fake.
func (a Address) FriendlyString(bounceable, testnet bool) string {
	b := make([]byte, 36)
	b[0] = 0x51
	if bounceable {
		b[0] = 0x11
	}
	if testnet {
		b[0] |= 0x80
	}
	b[1] = byte(a.Workchain)
	copy(b[2:34], a.Hash[:])
	binary.BigEndian.PutUint16(b[34:], crc16(b[:34]))
	return base64.URLEncoding.EncodeToString(b)
}

// crc16 is CRC-16/XMODEM (poly 0x1021, init 0), the checksum TON addresses use.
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

// NormalizeHash returns a transaction hash as 64 lower-case hex digits,
// whether the API gave hex (tonapi) or base64 (toncenter v3).
func NormalizeHash(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) == 64 {
		if b, err := hex.DecodeString(s); err == nil {
			return hex.EncodeToString(b), nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == 32 {
			return hex.EncodeToString(b), nil
		}
	}
	return "", fmt.Errorf("tonwatch: unrecognised transaction hash")
}
