package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mrjvadi/products/kit/copycheck"
)

var moduleLine = regexp.MustCompile(`(?m)^module\s+(\S+)`)

// modules are the platform's Go modules, relative to root: those built on
// platform-sdk-go (and it). A working copy of a module under another directory
// name is not one.
func modules(root string) ([]string, error) {
	var out []string
	for _, glob := range []string{"*/go.mod", "products/*/go.mod"} {
		found, err := filepath.Glob(filepath.Join(root, glob))
		if err != nil {
			return nil, err
		}
		for _, mod := range found {
			data, err := os.ReadFile(mod)
			if err != nil {
				return nil, err
			}
			dir := filepath.Dir(mod)
			name := moduleLine.FindSubmatch(data)
			if name == nil || path.Base(string(name[1])) != filepath.Base(dir) || filepath.Base(dir) == "devstack" ||
				!strings.Contains(string(data), "github.com/mrjvadi/platform-sdk-go") {
				continue
			}
			rel, err := filepath.Rel(root, dir)
			if err != nil {
				return nil, err
			}
			out = append(out, filepath.ToSlash(rel))
		}
	}
	slices.Sort(out)
	return out, nil
}

// Directories of test helpers and development tools, and the copy check's own
// tables of forbidden words.
var skipped = []string{"copycheck", "testdata", "testdb", "testutil", "paneltest", "shoptest", "demo", "tools", "vendor", "node_modules", "dist"}

// webOnly speak on web pages, where Persian digits are allowed; bots write none.
var webOnly = []string{"panel", "tgagent"}

// findings are what one module holds: the lines with text in Go code, and the
// breaches of the copy check in those literals and in its catalogues.
type findings struct{ text, copy []string }

func scan(root, module string) (findings, error) {
	var out findings
	base := filepath.Join(root, module)
	err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			if p != base && (strings.HasPrefix(d.Name(), ".") || slices.Contains(skipped, d.Name())) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		switch dir := filepath.Base(filepath.Dir(p)); {
		case (dir == "lang" || dir == "locales") && strings.HasSuffix(p, ".json"):
			found, err := catalogue(p, rel)
			out.copy = append(out.copy, found...)
			return err
		case !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go"):
			return nil
		}
		return out.goFile(p, rel)
	})
	return out, err
}

func (f *findings) goFile(file, rel string) error {
	texts, err := literals(file)
	last := 0
	for _, t := range texts {
		at := rel + ":" + strconv.Itoa(t.line)
		if t.line != last && persian(t.text) {
			f.text, last = append(f.text, at), t.line
		}
		for _, found := range copycheck.Text("fa", at, t.text) {
			if found.Rule == copycheck.RulePersianDigits && slices.Contains(webOnly, strings.Split(filepath.ToSlash(rel), "/")[0]) {
				continue
			}
			f.copy = append(f.copy, found.String())
		}
	}
	return err
}

func persian(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Arabic, r) && unicode.IsLetter(r) })
}

// worded says a literal is a text to review: it has Persian letters or a number
// in Persian digits. One digit alone belongs to a table that reads input.
func worded(s string) bool {
	return persian(s) || utf8.RuneCountInString(s) > 1 &&
		strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII && unicode.IsDigit(r) })
}

type literal struct {
	line int
	text string
}

// literals are the worded string literals of file, a raw one cut into its lines. Comments are not literals; a generated file has none.
func literals(file string) ([]literal, error) {
	set := token.NewFileSet()
	tree, err := parser.ParseFile(set, file, nil, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	if ast.IsGenerated(tree) {
		return nil, nil
	}
	var out []literal
	ast.Inspect(tree, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		text, err := strconv.Unquote(lit.Value)
		if err != nil || !worded(text) {
			return true
		}
		first := set.Position(lit.Pos()).Line
		if !strings.HasPrefix(lit.Value, "`") {
			out = append(out, literal{first, text})
			return true
		}
		for i, row := range strings.Split(text, "\n") {
			if worded(row) {
				out = append(out, literal{first + i, row})
			}
		}
		return true
	})
	slices.SortStableFunc(out, func(a, b literal) int { return a.line - b.line })
	return out, nil
}

// messages are the texts of one language file, every plural form.
func messages(file string) (map[string][]string, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var c struct {
		Messages map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	out := map[string][]string{}
	for key, m := range c.Messages {
		forms, plural := m.(map[string]any)
		if !plural {
			forms = map[string]any{"other": m}
		}
		for _, form := range slices.Sorted(maps.Keys(forms)) {
			text, _ := forms[form].(string)
			out[key] = append(out[key], text)
		}
	}
	return out, nil
}

// catalogue is the copy check of one language file, without what the
// copy-exceptions.txt beside it excuses. Whether an exception is still needed
// is the product's own test (bottext.Review) to say.
func catalogue(file, rel string) ([]string, error) {
	all, err := messages(file)
	if err != nil {
		return nil, err
	}
	code := strings.TrimSuffix(filepath.Base(file), ".json")
	var found []copycheck.Finding
	for _, key := range slices.Sorted(maps.Keys(all)) {
		if !copycheck.Spoken(key) {
			continue
		}
		for _, text := range all[key] {
			found = append(found, copycheck.Text(code, key, text)...)
		}
	}
	excused, err := os.ReadFile(filepath.Join(filepath.Dir(file), "copy-exceptions.txt"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var out []string
	for _, f := range copycheck.Except(found, copycheck.ParseExceptions(string(excused))) {
		if f.Rule != copycheck.RuleException {
			out = append(out, rel+": "+f.String())
		}
	}
	return out, nil
}
