// Package sealfile encrypts a file with a passphrase a person chose, in the
// age format (https://age-encryption.org), so it opens with the standard
// `age -d` tool and no program of ours.
package sealfile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"runtime"

	"filippo.io/age"
)

// MinPassphrase is the shortest passphrase accepted for sealing.
const MinPassphrase = 10

// workFactor is log2 of the scrypt cost. 15 needs 32 MB for a moment; 18 needs
// 256 MB, which is more than a rented bot's container has (it was OOM-killed).
// TestTheKeyDerivationFitsASmallContainer guards it.
const workFactor = 15

// sealing lets one seal run at a time in a process, so the key derivation's
// memory is never needed twice.
var sealing = make(chan struct{}, 1) //nolint:gochecknoglobals // a process-wide limit on memory

var (
	// ErrWeak: the passphrase is shorter than MinPassphrase.
	ErrWeak = errors.New("sealfile: passphrase is too short")
	// ErrPassphrase: the passphrase does not open the file.
	ErrPassphrase = errors.New("sealfile: wrong passphrase or damaged file")
)

// SealTo encrypts what write produces into dst as it comes, so the plain text
// is never held whole.
func SealTo(dst io.Writer, passphrase string, write func(io.Writer) error) error {
	if len([]rune(passphrase)) < MinPassphrase {
		return ErrWeak
	}
	r, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return fmt.Errorf("sealfile: %w", err)
	}
	r.SetWorkFactor(workFactor)
	sealing <- struct{}{}
	defer func() { <-sealing }()
	w, err := age.Encrypt(dst, r)
	if err != nil {
		return fmt.Errorf("sealfile: %w", err)
	}
	runtime.GC() // give the key derivation's memory back before the data needs room
	if err := write(w); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("sealfile: %w", err)
	}
	return nil
}

// Seal encrypts data with passphrase.
func Seal(passphrase string, data []byte) ([]byte, error) {
	var out bytes.Buffer
	err := SealTo(&out, passphrase, func(w io.Writer) error {
		_, werr := w.Write(data)
		return werr
	})
	if err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Open decrypts a file made by Seal, also one sealed with a higher work factor.
func Open(passphrase string, sealed []byte) ([]byte, error) {
	id, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return nil, ErrPassphrase
	}
	r, err := age.Decrypt(bytes.NewReader(sealed), id)
	if err != nil {
		return nil, ErrPassphrase
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, ErrPassphrase
	}
	return data, nil
}
