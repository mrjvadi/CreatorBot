package panelapitest_test

import (
	"strings"
	"testing"

	"github.com/mrjvadi/products/kit/panelapi/panelapitest"
)

type recorder struct {
	testing.TB
	failed string
}

func (r *recorder) Helper()                   {}
func (r *recorder) Errorf(f string, a ...any) { r.failed = strings.TrimSpace(f) + "!" }
func (r *recorder) Fatalf(f string, a ...any) { r.failed = "fatal" }

func TestANullListIsReportedWithItsPath(t *testing.T) {
	r := &recorder{TB: t}
	panelapitest.NoNulls(r, "x", []byte(`{"items":[{"missing":null,"tags":[]}]}`))
	if r.failed == "" {
		t.Fatal("a null list was accepted")
	}
}

func TestAListedNullableFieldIsAccepted(t *testing.T) {
	r := &recorder{TB: t}
	panelapitest.NoNulls(r, "x", []byte(`{"items":[{"end_at":null,"tags":[]}]}`), "items[].end_at")
	if r.failed != "" {
		t.Fatal("an allowed null was refused")
	}
}
