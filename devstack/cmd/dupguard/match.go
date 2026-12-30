package main

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"io"
	"slices"
	"strings"
)

type pos struct{ file, at int }

func hashLines(lines []line) uint64 {
	h := fnv.New64a()
	for _, l := range lines {
		_, _ = io.WriteString(h, l.text) // a hash never fails
		_, _ = h.Write([]byte{'\n'})
	}
	return h.Sum64()
}

// index lists where every window of lines occurs.
func index(files []file, window int) map[uint64][]pos {
	idx := map[uint64][]pos{}
	for f := range files {
		for at := 0; at+window <= len(files[f].lines); at++ {
			h := hashLines(files[f].lines[at : at+window])
			idx[h] = append(idx[h], pos{f, at})
		}
	}
	return idx
}

type pair struct{ a, b string }

func (p pair) String() string { return p.a + " " + p.b }

// measure counts, per pair, the lines of each side that are also in the other;
// the pair's number is the mean of the two sides.
func measure(files []file, idx map[uint64][]pos, products []string, window int) map[pair]int {
	covered := map[pair]map[pos]bool{} // (from, to) -> lines of from found in to
	for _, at := range idx {
		for _, x := range at {
			for _, y := range at {
				from, to := files[x.file].product, files[y.file].product
				if from == to {
					continue
				}
				k := pair{from, to}
				if covered[k] == nil {
					covered[k] = map[pos]bool{}
				}
				for i := range window {
					covered[k][pos{x.file, x.at + i}] = true
				}
			}
		}
	}
	out := map[pair]int{}
	for i, a := range products {
		for _, b := range products[i+1:] {
			out[pair{a, b}] = (len(covered[pair{a, b}]) + len(covered[pair{b, a}]) + 1) / 2
		}
	}
	return out
}

// block is one stretch of copied lines and the places it is in.
type block struct {
	size   int
	places []string
}

// longest is how far the run at x continues equally in another product.
func longest(files []file, x pos, others []pos) (int, []pos) {
	best, at := 0, []pos(nil)
	a := files[x.file].lines
	for _, y := range others {
		if files[y.file].product == files[x.file].product {
			continue
		}
		b := files[y.file].lines
		n := 0
		for x.at+n < len(a) && y.at+n < len(b) && a[x.at+n].text == b[y.at+n].text {
			n++
		}
		if n > best {
			best, at = n, at[:0]
		}
		if n == best {
			at = append(at, y)
		}
	}
	return best, at
}

// blocks lists the copied stretches, biggest first: size times extra copies.
func blocks(files []file, idx map[uint64][]pos, window int) []block {
	seen := map[pos]bool{}
	var out []block
	for f := range files {
		lines := files[f].lines
		for at := 0; at+window <= len(lines); at++ {
			x := pos{f, at}
			if seen[x] {
				continue
			}
			n, others := longest(files, x, idx[hashLines(lines[at:at+window])])
			if n < window {
				continue
			}
			b := block{size: n}
			named := map[string]bool{}
			for _, p := range append([]pos{x}, others...) {
				name := files[p.file].product
				if !named[name] {
					named[name] = true
					b.places = append(b.places, fmt.Sprintf("%s:%d", files[p.file].path, files[p.file].lines[p.at].no))
				}
				for i := range n {
					seen[pos{p.file, p.at + i}] = true
				}
			}
			out = append(out, b)
			at += n - 1
		}
	}
	slices.SortFunc(out, func(a, b block) int {
		return cmp.Or(cmp.Compare(b.size*(len(b.places)-1), a.size*(len(a.places)-1)), cmp.Compare(a.places[0], b.places[0]))
	})
	return out
}

func printBlocks(w io.Writer, all []block, top int) {
	if top <= 0 {
		return
	}
	fmt.Fprintf(w, "worst %d duplicates (equal lines, without blanks, comments and imports):\n", min(top, len(all)))
	for i, b := range all[:min(top, len(all))] {
		fmt.Fprintf(w, "%3d. %4d lines  %s\n", i+1, b.size, strings.Join(b.places, "  "))
	}
}
