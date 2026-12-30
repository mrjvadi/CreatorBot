package agent

import (
	"os"
	"path/filepath"
	"testing"
)

const meminfoFixture = `MemTotal:       16318412 kB
MemFree:          812344 kB
MemAvailable:    8388608 kB
Buffers:          234560 kB
Cached:          6543210 kB
`

func TestMemAvailableIsReadFromMeminfoInMegabytes(t *testing.T) {
	p := filepath.Join(t.TempDir(), "meminfo")
	os.WriteFile(p, []byte(meminfoFixture), 0o644)
	got, err := ReadMemAvailable(p)
	if err != nil || got != 8192 {
		t.Fatalf("got %d, %v; want 8192", got, err)
	}
}

func TestMeminfoWithoutMemAvailableIsAnError(t *testing.T) {
	p := filepath.Join(t.TempDir(), "meminfo")
	os.WriteFile(p, []byte("MemTotal: 1 kB\nMemFree: 1 kB\n"), 0o644)
	if _, err := ReadMemAvailable(p); err == nil {
		t.Fatal("want error")
	}
}

func TestMeminfoWithAGarbledValueIsAnError(t *testing.T) {
	for _, body := range []string{"MemAvailable: lots kB\n", "MemAvailable: 12\n", "MemAvailable: -5 kB\n"} {
		p := filepath.Join(t.TempDir(), "meminfo")
		os.WriteFile(p, []byte(body), 0o644)
		if _, err := ReadMemAvailable(p); err == nil {
			t.Errorf("%q: want error", body)
		}
	}
}

func TestAMissingMeminfoIsAnError(t *testing.T) {
	if _, err := ReadMemAvailable(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("want error")
	}
}

func TestTheRealProcMeminfoIsReadableOnLinux(t *testing.T) {
	if _, err := os.Stat("/proc/meminfo"); err != nil {
		t.Skip("no /proc/meminfo")
	}
	if got, err := ProcMemAvailable(); err != nil || got <= 0 {
		t.Fatalf("got %d, %v", got, err)
	}
}
