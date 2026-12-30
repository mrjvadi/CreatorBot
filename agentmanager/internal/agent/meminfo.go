package agent

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// ProcMemAvailable reads MemAvailable from /proc/meminfo, in MB.
func ProcMemAvailable() (int64, error) { return ReadMemAvailable("/proc/meminfo") }

// ReadMemAvailable reads MemAvailable from a meminfo-format file, in MB.
//
// MemAvailable, not MemFree: the kernel's own estimate of what a new process
// can have without swapping, counting reclaimable cache. MemFree on a
// healthy server is near zero (DESIGN.md §8).
func ReadMemAvailable(path string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		rest, ok := strings.CutPrefix(sc.Text(), "MemAvailable:")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) != 2 || fields[1] != "kB" {
			return 0, fmt.Errorf("agent: unexpected MemAvailable line")
		}
		kb, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil || kb < 0 {
			return 0, fmt.Errorf("agent: unreadable MemAvailable value")
		}
		return kb / 1024, nil
	}
	if err := sc.Err(); err != nil {
		return 0, err
	}
	return 0, errors.New("agent: no MemAvailable in meminfo")
}
