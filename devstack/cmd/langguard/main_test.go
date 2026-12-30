package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const mod = "module x/products/shop\n\nrequire github.com/mrjvadi/platform-sdk-go v0.0.0\n"

func TestTheCeilingsOnlyGoDown(t *testing.T) {
	root := tree(t, map[string]string{
		"products/shop/go.mod": mod,
		// A comment, a test and a dev tool do not count; a number in Persian
		// digits is a breach, one digit of a table is not.
		"products/shop/a.go":        "package a\n\n// سلام\nvar d = \"۰۱۲\"\nvar e = \"۵\"\nvar s = \"سلام\" + \"دنیا\"\nvar r = `یک\nhello\nدو`\n",
		"products/shop/a_test.go":   "package a\n\nvar x = \"متن\"\n",
		"products/shop/demo/d.go":   "package demo\n\nvar x = \"متن\"\n",
		"products/shop-lane/go.mod": mod,
		"products/shop-lane/a.go":   "package a\n\nvar x = \"متن\"\n",
		// One breach in a catalogue, one excused, a panel sample ignored.
		"products/shop/lang/fa.json":             `{"messages":{"a":"ورودی نامعتبر","b":"سلام 🌱","var.x":"123"}}`,
		"products/shop/lang/copy-exceptions.txt": "fa b emoji the shop's leaf",
	})
	o := options{root: root, ceiling: filepath.Join(root, "c.tsv"), record: true}
	if _, err := run(io.Discard, o); err != nil {
		t.Fatal(err)
	}
	got, err := read(o.ceiling)
	if err != nil || len(got) != 1 || got["products/shop"] != (counts{3, 2}) {
		t.Fatal(got, err)
	}
	o.record, o.lower = false, true
	grow := filepath.Join(root, "products/shop/b.go")
	if err := os.WriteFile(grow, []byte("package a\n\nvar y = \"تازه\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, err := run(io.Discard, o); ok || err != nil {
		t.Fatal("new text passes", err)
	}
	for _, f := range []string{"b.go", "a.go", "lang/fa.json"} {
		if err := os.Remove(filepath.Join(root, "products/shop", f)); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := run(io.Discard, o); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if got, _ := read(o.ceiling); got["products/shop"] != (counts{}) {
		t.Fatal("the gain was not kept", got)
	}
}
