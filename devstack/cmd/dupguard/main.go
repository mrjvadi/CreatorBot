// Command dupguard finds code copied between two products and keeps it from
// growing (products/kit/SPEC-SHARED-MODULES.md, S7). For every pair of
// products it counts the lines that sit in a run of at least -window equal
// lines in both, and compares that with the recorded ceiling of the pair. The
// ceiling only goes down: -lower writes a smaller number, nothing writes a
// bigger one.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func main() {
	root := flag.String("root", "..", "repository root (holds products/)")
	ceiling := flag.String("ceiling", "dupguard.ceiling.tsv", "recorded ceiling per pair")
	window := flag.Int("window", 8, "shortest run of equal lines that counts")
	top := flag.Int("top", 10, "how many of the worst duplicates to print")
	lower := flag.Bool("lower", false, "record the smaller numbers as the new ceiling")
	record := flag.Bool("init", false, "write the ceiling file (refused when it exists)")
	flag.Parse()
	ok, err := run(os.Stdout, options{
		root: *root, ceiling: filepath.Clean(*ceiling), window: *window, top: *top, lower: *lower, record: *record,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "dupguard:", err)
		os.Exit(2)
	}
	if !ok {
		os.Exit(1)
	}
}

type options struct {
	root, ceiling string
	window, top   int
	lower, record bool
}

// run reports on w and returns false when a pair is over its ceiling.
func run(w io.Writer, o options) (bool, error) {
	if o.window < 2 {
		return false, fmt.Errorf("window must be at least 2")
	}
	files, products, err := load(o.root)
	if err != nil {
		return false, err
	}
	if len(products) < 2 {
		return false, fmt.Errorf("found %d products under %s: nothing to compare", len(products), o.root)
	}
	idx := index(files, o.window)
	now := measure(files, idx, products, o.window)
	printBlocks(w, blocks(files, idx, o.window), o.top)
	if o.record {
		return true, create(o.ceiling, now)
	}
	old, err := read(o.ceiling)
	if err != nil {
		return false, err
	}
	ok, shrunk := compare(w, old, now)
	if o.lower && len(shrunk) > 0 {
		return ok, write(o.ceiling, lowered(old, now))
	}
	if len(shrunk) > 0 {
		fmt.Fprintf(w, "%d pairs are below their ceiling: run `go run ./cmd/dupguard -lower` in devstack to keep the gain\n", len(shrunk))
	}
	return ok, nil
}
