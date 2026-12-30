package main

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// nilopsd never talks to a model or to the web: no package of its own may name
// one.
func TestTheBrokerImportsNeitherModelNorWeb(t *testing.T) {
	banned := []string{"net/http", "/internal/llm", "/internal/agent", "/internal/tools", "/internal/fetch", "/internal/search",
		"/internal/webpage", "/internal/browser", "/internal/providers", "platform-sdk-go/tg", "platform-contracts/ai/"}
	files := 0
	for _, root := range []string{".", "../../internal/ops"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			files++
			for _, imp := range f.Imports {
				name, _ := strconv.Unquote(imp.Path.Value)
				for _, b := range banned {
					if strings.Contains(name, b) {
						t.Errorf("%s imports %s", path, name)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 8 {
		t.Fatalf("only %d files were looked at", files)
	}
}
