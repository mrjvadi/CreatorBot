package sealfile

import (
	"bytes"
	"runtime"
	"testing"

	"filippo.io/age"
)

// The bot's container can be 96 MB: the key derivation (128·8·2^factor bytes)
// must stay a small part of it, and a seal must not allocate more.
func TestTheKeyDerivationFitsASmallContainer(t *testing.T) {
	if need := 128 * 8 * (1 << workFactor); need > 32<<20 {
		t.Fatalf("work factor %d needs %d MB", workFactor, need>>20)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := Seal("correct horse battery", []byte("x")); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 40<<20 {
		t.Fatalf("one seal allocated %d MB", got>>20)
	}
}

// Files made with the old factor still open.
func TestAFileSealedWithTheOldFactorStillOpens(t *testing.T) {
	r, err := age.NewScryptRecipient("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	r.SetWorkFactor(18)
	var out bytes.Buffer
	w, err := age.Encrypt(&out, r)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("old"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := Open("correct horse battery", out.Bytes())
	if err != nil || string(got) != "old" {
		t.Fatal(string(got), err)
	}
}
