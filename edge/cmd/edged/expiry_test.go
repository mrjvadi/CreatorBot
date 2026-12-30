package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeCert(t *testing.T, dir, name string, ends time.Time) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{name},
		NotBefore: ends.Add(-90 * 24 * time.Hour), NotAfter: ends}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "issuer", name)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	raw := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(filepath.Join(path, name+".crt"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyAServedNameNearItsEndIsReported(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	writeCert(t, dir, "removed.example.com", now.Add(-24*time.Hour))
	writeCert(t, dir, "soon.example.com", now.Add(5*24*time.Hour))
	writeCert(t, dir, "later.example.com", now.Add(9*24*time.Hour))
	writeCert(t, dir, "fine.example.com", now.Add(60*24*time.Hour))
	e := &expiry{dir: dir, now: func() time.Time { return now },
		allowed: func(_ context.Context, host string) (bool, error) { return host != "removed.example.com", nil }}
	if got := e.near(context.Background()); got.Host != "soon.example.com" || !got.Expires.Equal(now.Add(5*24*time.Hour)) {
		t.Fatalf("got %+v", got)
	}
	e2 := &expiry{dir: t.TempDir(), now: e.now, allowed: e.allowed}
	if got := e2.near(context.Background()); got.Host != "" {
		t.Fatalf("an empty store: %+v", got)
	}
}
