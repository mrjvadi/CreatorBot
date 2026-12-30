package sealfile_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/mrjvadi/products/kit/sealfile"
)

func TestOnlyTheRightPassphraseOpensAFile(t *testing.T) {
	plain := []byte("customer list")
	sealed, err := sealfile.Seal("correct horse battery", plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, plain) || !bytes.HasPrefix(sealed, []byte("age-encryption.org/v1")) {
		t.Fatal("not an age file, or the content is in it")
	}
	got, err := sealfile.Open("correct horse battery", sealed)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatal(err)
	}
	if _, err := sealfile.Open("wrong passphrase!", sealed); !errors.Is(err, sealfile.ErrPassphrase) {
		t.Fatal(err)
	}
}

func TestAShortPassphraseIsRefused(t *testing.T) {
	if _, err := sealfile.Seal("short", nil); !errors.Is(err, sealfile.ErrWeak) {
		t.Fatal(err)
	}
}
