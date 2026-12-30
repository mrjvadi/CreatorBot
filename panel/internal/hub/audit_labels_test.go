package hub

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The audit page shows a person words, not routes: every operator route that
// changes something needs a name there, and the name needs its Persian.
func TestEveryAuditedRouteHasAName(t *testing.T) {
	const src = "../../web/src/"
	labels, err := os.ReadFile(src + "auditLabels.ts")
	if err != nil {
		t.Fatal(err)
	}
	named := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^  '([^']+)': '((?:[^'\\]|\\.)*)',$`).FindAllStringSubmatch(string(labels), -1) {
		named[m[1]] = m[2]
	}
	var persian strings.Builder
	files, err := filepath.Glob(src + "i18n*.ts*")
	if err != nil || len(files) == 0 {
		t.Fatal("no translation files", err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		persian.Write(b)
	}
	for pattern := range routePerms {
		if strings.HasPrefix(pattern, "GET ") {
			continue
		}
		label, ok := named[pattern]
		if !ok {
			t.Errorf("%s has no name in web/src/auditLabels.ts", pattern)
		} else if !strings.Contains(persian.String(), "'"+label+"':") {
			t.Errorf("%s: %q has no Persian", pattern, label)
		}
	}
}
