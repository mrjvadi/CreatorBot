package fingerprint_test

import (
	"testing"

	"github.com/mrjvadi/monitor/internal/fingerprint"
)

func TestNumbersAndIdsDoNotMakeANewError(t *testing.T) {
	same := [][2]string{
		{"dial tcp [ip]:5432: timeout after 30s", "dial tcp [ip]:6432: timeout after 5s"},
		{`no row "abc123"`, `no row "zzz"`},
		{"instance inst:abc failed", "instance inst:def failed"},
		{"order 9f2c4b7a1d8e failed", "order 0a1b2c3d4e5f failed"},
		{"job 3fa85f64-5717-4562-b3fc-2c963f66afa6 lost", "job 11111111-2222-3333-4444-555555555555 lost"},
	}
	for _, p := range same {
		a, b := fingerprint.Of("s", "error", "m", p[0], ""), fingerprint.Of("s", "error", "m", p[1], "")
		if a != b {
			t.Errorf("%q and %q differ: %q %q", p[0], p[1], fingerprint.Normal(p[0]), fingerprint.Normal(p[1]))
		}
	}
}

func TestSourceTextAndCodeTellErrorsApart(t *testing.T) {
	base := fingerprint.Of("walletd", "error", "transfer failed", "no funds", "c1")
	for name, other := range map[string]string{
		"source": fingerprint.Of("creatord", "error", "transfer failed", "no funds", "c1"),
		"kind":   fingerprint.Of("walletd", "panic", "transfer failed", "no funds", "c1"),
		"text":   fingerprint.Of("walletd", "error", "transfer failed", "timeout", "c1"),
		"code":   fingerprint.Of("walletd", "error", "transfer failed", "no funds", "c2"),
	} {
		if other == base {
			t.Errorf("%s did not tell them apart", name)
		}
	}
}
