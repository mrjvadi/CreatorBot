package agent

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// HostFacts is what the machine says about itself, for the operator's
// capacity advice. A zero field means unreadable; the heartbeat then omits it.
type HostFacts struct {
	MemTotalMB     int64
	MemAvailableMB int64
	CPUCount       int
	Load1, Load5   float64
}

// ProcHostFacts reads /proc. It never fails: facts that cannot be read stay
// zero and the server is simply reported as unknown.
func ProcHostFacts() HostFacts {
	return ReadHostFacts("/proc/meminfo", "/proc/loadavg", runtime.NumCPU())
}

// ReadHostFacts reads meminfo- and loadavg-format files.
func ReadHostFacts(meminfo, loadavg string, cpus int) HostFacts {
	h := HostFacts{CPUCount: cpus}
	if f, err := os.Open(meminfo); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := sc.Text()
			for _, k := range [...]string{"MemTotal:", "MemAvailable:"} {
				rest, ok := strings.CutPrefix(line, k)
				if !ok {
					continue
				}
				fs := strings.Fields(rest)
				if len(fs) != 2 || fs[1] != "kB" {
					continue
				}
				kb, err := strconv.ParseInt(fs[0], 10, 64)
				if err != nil || kb < 0 {
					continue
				}
				if k == "MemTotal:" {
					h.MemTotalMB = kb / 1024
				} else {
					h.MemAvailableMB = kb / 1024
				}
			}
		}
		_ = f.Close()
	}
	if b, err := os.ReadFile(loadavg); err == nil {
		fs := strings.Fields(string(b))
		if len(fs) >= 2 {
			h.Load1, _ = strconv.ParseFloat(fs[0], 64)
			h.Load5, _ = strconv.ParseFloat(fs[1], 64)
		}
	}
	return h
}
