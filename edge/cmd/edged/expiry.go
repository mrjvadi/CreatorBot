package main

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// Certificates are renewed about a month before they end; one this close means
// renewing has been failing for weeks.
const (
	certificateNear = 14 * 24 * time.Hour
	certificateLook = time.Hour
)

// expiry finds the certificate in the shared store that ends first among
// those of names still served.
type expiry struct {
	dir     string
	allowed func(context.Context, string) (bool, error)
	now     func() time.Time

	mu    sync.Mutex
	at    time.Time
	found creatorv1.EdgeCertificate
}

// near is zero when no served name's certificate ends soon. The store is read
// at most once an hour.
func (e *expiry) near(ctx context.Context) creatorv1.EdgeCertificate {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.at.IsZero() && e.now().Sub(e.at) < certificateLook {
		return e.found
	}
	for _, c := range ending(e.dir, e.now().Add(certificateNear)) {
		ok, err := e.allowed(ctx, c.Host)
		if err != nil {
			return e.found // creator cannot be asked: look again next time
		}
		// A removed name keeps its file for ever and is not renewed.
		if ok {
			e.at, e.found = e.now(), c
			return c
		}
	}
	e.at, e.found = e.now(), creatorv1.EdgeCertificate{}
	return e.found
}

// ending lists the certificates under dir that end before limit, soonest first.
func ending(dir string, limit time.Time) []creatorv1.EdgeCertificate {
	var out []creatorv1.EdgeCertificate
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".crt") {
			return nil //nolint:nilerr // an unreadable entry is no certificate
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil //nolint:nilerr // as above
		}
		block, _ := pem.Decode(raw)
		if block == nil {
			return nil
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err == nil && len(cert.DNSNames) > 0 && cert.NotAfter.Before(limit) {
			out = append(out, creatorv1.EdgeCertificate{Host: cert.DNSNames[0], Expires: cert.NotAfter})
		}
		return nil
	})
	slices.SortFunc(out, func(a, b creatorv1.EdgeCertificate) int { return a.Expires.Compare(b.Expires) })
	return out
}
