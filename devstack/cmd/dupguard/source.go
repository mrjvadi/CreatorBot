package main

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// line is one meaningful line of a source file, without its spacing.
type line struct {
	text string
	no   int // in the file
}

type file struct {
	product, path string
	lines         []line
}

var (
	kitRequire = regexp.MustCompile(`(?m)^\s*(require\s+)?github\.com/mrjvadi/products/kit\s+v`)
	// Lines every file has: they would join unrelated runs into one.
	noise = regexp.MustCompile(`^([\s{}()\[\],;]*|\)\s*\{|\} else \{|<\/?>|<\/div>|return( nil| err)?;?|import .*|"[^"]*"|\w+ "[^"]*"|package \w+)$`)
)

// load reads the code of every product built on kit. kit and webkit are where
// shared code belongs, so they are not compared.
func load(root string) ([]file, []string, error) {
	mods, err := filepath.Glob(filepath.Join(root, "products", "*", "go.mod"))
	if err != nil {
		return nil, nil, err
	}
	var files []file
	var products []string
	for _, mod := range mods {
		dir := filepath.Dir(mod)
		data, err := os.ReadFile(mod)
		if err != nil {
			return nil, nil, err
		}
		if filepath.Base(dir) == "kit" || !kitRequire.Match(data) {
			continue
		}
		got, err := walk(filepath.Base(dir), dir)
		if err != nil {
			return nil, nil, err
		}
		products = append(products, filepath.Base(dir))
		files = append(files, got...)
	}
	slices.Sort(products)
	return files, products, nil
}

func skipDir(name string) bool {
	switch name {
	case "node_modules", "dist", "migrations", "testdata", "paneltest":
		return true
	}
	return strings.HasPrefix(name, ".")
}

func isCode(name string) bool {
	switch filepath.Ext(name) {
	case ".go":
		return !strings.HasSuffix(name, "_test.go")
	case ".ts", ".tsx":
		return !strings.Contains(name, ".test.") && !strings.HasSuffix(name, ".d.ts")
	case ".css":
		return true
	}
	return false
}

func walk(product, dir string) ([]file, error) {
	var out []file
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			if path != dir && skipDir(d.Name()) {
				return filepath.SkipDir
			}
		case isCode(d.Name()):
			lines, err := read1(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			out = append(out, file{product: product, path: product + "/" + filepath.ToSlash(rel), lines: lines})
		}
		return nil
	})
	return out, err
}

// read1 returns the meaningful lines of a file, none for a generated one.
func read1(path string) ([]line, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []line
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	block := false
	for no := 1; sc.Scan(); no++ {
		text := strings.Join(strings.Fields(sc.Text()), " ")
		if no <= 5 && strings.Contains(text, "Code generated") && strings.Contains(text, "DO NOT EDIT") {
			return nil, nil
		}
		if block {
			block = !strings.Contains(text, "*/")
			continue
		}
		if strings.HasPrefix(text, "/*") || strings.HasPrefix(text, "{/*") {
			block = !strings.Contains(text, "*/")
			continue
		}
		if strings.HasPrefix(text, "//") || noise.MatchString(text) {
			continue
		}
		out = append(out, line{text: text, no: no})
	}
	return out, sc.Err()
}
