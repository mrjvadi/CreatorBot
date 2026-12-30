// Command langguard holds each module's words to two ceilings. "text": source
// lines holding a string literal with Persian letters, which belong in the
// catalogues of products/kit/lang (SPEC-LANGUAGES.md, §3). "copy": breaches of
// the copy check (rules/22-bot-ux.md §11.9, products/kit/copycheck) in those
// literals and in the catalogues. A ceiling only goes down: -lower writes a
// smaller number, nothing writes a bigger one. Tests, dev tools, generated
// files and comments do not count.
//
//	go run ./cmd/langguard                       every module
//	go run ./cmd/langguard -v products/guardian  one module, listing every line
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

func main() {
	root := flag.String("root", "..", "repository root")
	ceiling := flag.String("ceiling", "langguard.ceiling.tsv", "recorded ceiling per module")
	lower := flag.Bool("lower", false, "record the smaller numbers as the new ceiling")
	record := flag.Bool("init", false, "write the ceiling file (refused when it exists)")
	verbose := flag.Bool("v", false, "list every counted line")
	flag.Parse()
	ok, err := run(os.Stdout, options{root: *root, ceiling: filepath.Clean(*ceiling), only: flag.Args(),
		lower: *lower, record: *record, verbose: *verbose})
	if err != nil {
		fmt.Fprintln(os.Stderr, "langguard:", err)
		os.Exit(2)
	}
	if !ok {
		os.Exit(1)
	}
}

type options struct {
	root, ceiling          string
	only                   []string
	lower, record, verbose bool
}

type counts struct{ text, copy int }

// run reports on w and returns false when a module is over a ceiling.
func run(w io.Writer, o options) (bool, error) {
	now, err := measure(w, o)
	if err != nil {
		return false, err
	}
	if o.record {
		return true, create(o.ceiling, now)
	}
	old, err := read(o.ceiling)
	if err != nil {
		return false, err
	}
	ok, shrunk := compare(w, old, now)
	switch {
	case o.lower && shrunk > 0:
		for m, n := range now {
			if have, listed := old[m]; listed {
				old[m] = counts{min(n.text, have.text), min(n.copy, have.copy)}
			}
		}
		return ok, write(o.ceiling, old)
	case shrunk > 0:
		fmt.Fprintf(w, "%d modules are below their ceiling: run `go run ./cmd/langguard -lower` in devstack to keep the gain\n", shrunk)
	}
	return ok, nil
}

func measure(w io.Writer, o options) (map[string]counts, error) {
	mods, err := modules(o.root)
	if err != nil {
		return nil, err
	}
	now := map[string]counts{}
	for _, m := range mods {
		if len(o.only) > 0 && !slices.Contains(o.only, m) {
			continue
		}
		found, err := scan(o.root, m)
		if err != nil {
			return nil, err
		}
		now[m] = counts{len(found.text), len(found.copy)}
		if o.verbose {
			for _, at := range append(found.text, found.copy...) {
				fmt.Fprintln(w, at)
			}
		}
	}
	return now, nil
}

// compare prints what differs. A module without a ceiling has one of zero: a
// new bot keeps its text in catalogues, and clean, from the start.
func compare(w io.Writer, old, now map[string]counts) (ok bool, shrunk int) {
	ok = true
	for _, m := range slices.Sorted(maps.Keys(now)) {
		n, limit := now[m], old[m]
		verdict := "ok  "
		switch {
		case n.text > limit.text || n.copy > limit.copy:
			ok, verdict = false, "FAIL"
		case n != limit:
			shrunk++
		}
		fmt.Fprintf(w, "%s %-20s text in Go %5d (ceiling %d), copy findings %4d (ceiling %d)\n", verdict, m, n.text, limit.text, n.copy, limit.copy)
	}
	if !ok {
		fmt.Fprintln(w, "move new text to the module's lang/*.json and fix the findings; list them with: go run ./cmd/langguard -v <module>")
	}
	return ok, shrunk
}

// The ceiling file is "module text copy" per row.
func read(path string) (map[string]counts, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("no ceiling recorded (run once with -init): %w", err)
	}
	out := map[string]counts{}
	for _, row := range strings.Split(string(raw), "\n") {
		f := strings.Fields(row)
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		if len(f) != 3 {
			return nil, fmt.Errorf("%s: bad row %q", path, row)
		}
		text, err1 := strconv.Atoi(f[1])
		bad, err2 := strconv.Atoi(f[2])
		if err1 != nil || err2 != nil || text < 0 || bad < 0 {
			return nil, fmt.Errorf("%s: bad number in %q", path, row)
		}
		out[f[0]] = counts{text, bad}
	}
	return out, nil
}

func write(path string, m map[string]counts) error {
	var b strings.Builder
	b.WriteString("# module, lines of Persian text in Go code, copy findings (devstack/cmd/langguard). Numbers only go down.\n")
	for _, k := range slices.Sorted(maps.Keys(m)) {
		fmt.Fprintf(&b, "%s\t%d\t%d\n", k, m[k].text, m[k].copy)
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

func create(path string, m map[string]counts) error {
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s exists: the ceiling is only lowered (-lower)", path)
	}
	return write(path, m)
}
