package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
)

// The ceiling file is "product product lines" per row.

func read(path string) (map[pair]int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("no ceiling recorded (run once with -init): %w", err)
	}
	defer f.Close()
	out := map[pair]int{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		row := strings.Fields(sc.Text())
		if len(row) == 0 || strings.HasPrefix(row[0], "#") {
			continue
		}
		if len(row) != 3 {
			return nil, fmt.Errorf("%s: bad row %q", path, sc.Text())
		}
		n, err := strconv.Atoi(row[2])
		if err != nil || n < 0 {
			return nil, fmt.Errorf("%s: bad number in %q", path, sc.Text())
		}
		out[pair{row[0], row[1]}] = n
	}
	return out, sc.Err()
}

func sorted(m map[pair]int) []pair {
	return slices.SortedFunc(maps.Keys(m), func(a, b pair) int { return strings.Compare(a.String(), b.String()) })
}

func write(path string, m map[pair]int) error {
	var b strings.Builder
	b.WriteString("# Lines copied between two products (devstack/cmd/dupguard). Numbers only go down.\n")
	for _, p := range sorted(m) {
		fmt.Fprintf(&b, "%s\t%s\t%d\n", p.a, p.b, m[p])
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

func create(path string, m map[pair]int) error {
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s exists: the ceiling is only lowered (-lower)", path)
	}
	return write(path, m)
}

// compare prints every pair against its ceiling. A pair without one has a
// ceiling of zero: a new product starts on kit, not on a copy.
func compare(w io.Writer, old, now map[pair]int) (ok bool, shrunk []pair) {
	ok = true
	for _, p := range sorted(now) {
		limit, have := now[p], old[p]
		switch {
		case limit > have:
			ok = false
			fmt.Fprintf(w, "FAIL %-20s %5d lines copied, ceiling %d: move the shared part to kit\n", p, limit, have)
		case limit < have:
			shrunk = append(shrunk, p)
			fmt.Fprintf(w, "ok   %-20s %5d lines copied, ceiling %d\n", p, limit, have)
		default:
			fmt.Fprintf(w, "ok   %-20s %5d lines copied\n", p, limit)
		}
	}
	return ok, shrunk
}

// lowered keeps the smaller number of each pair; a pair that grew stays at
// its old ceiling, and one without a ceiling does not get one.
func lowered(old, now map[pair]int) map[pair]int {
	out := maps.Clone(old)
	for p, n := range now {
		if have, ok := old[p]; ok && n < have {
			out[p] = n
		}
	}
	return out
}
