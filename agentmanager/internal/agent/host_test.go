package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadHostFacts(t *testing.T) {
	d := t.TempDir()
	mi, la := filepath.Join(d, "meminfo"), filepath.Join(d, "loadavg")
	_ = os.WriteFile(mi, []byte("MemTotal:       8388608 kB\nMemFree: 1 kB\nMemAvailable:   3801088 kB\n"), 0o600)
	_ = os.WriteFile(la, []byte("0.52 0.40 0.30 1/200 999\n"), 0o600)
	h := ReadHostFacts(mi, la, 4)
	if h.MemTotalMB != 8192 || h.MemAvailableMB != 3712 || h.CPUCount != 4 || h.Load1 != 0.52 || h.Load5 != 0.40 {
		t.Fatalf("got %+v", h)
	}
	// unreadable files leave zeros, never an error
	z := ReadHostFacts(filepath.Join(d, "nope"), filepath.Join(d, "nope"), 0)
	if z.MemTotalMB != 0 || z.Load1 != 0 {
		t.Fatalf("got %+v", z)
	}
}
