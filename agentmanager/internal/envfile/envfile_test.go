package envfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.env")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAMissingFileIsEmptyNotAnError(t *testing.T) {
	got, err := Parse(filepath.Join(t.TempDir(), "nope.env"))
	if err != nil || len(got) != 0 {
		t.Fatalf("Parse = %v, %v; want empty, nil", got, err)
	}
}

func TestBlankLinesCommentsAndExportAreIgnored(t *testing.T) {
	got, err := Parse(write(t, "\n# comment\n  \nexport A=1\nB=2\n  # indented comment\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["A"] != "1" || got["B"] != "2" {
		t.Fatalf("got %v", got)
	}
}

func TestQuotesAreStrippedButNothingInsideIsInterpreted(t *testing.T) {
	got, err := Parse(write(t, "A=\"x $HOME \\n y\"\nB='it''s'\nC=\nD=\"\"\nE=a=b\nF=\"has # hash\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": `x $HOME \n y`, "B": `it''s`, "C": "", "D": "", "E": "a=b", "F": "has # hash"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestALaterLineOverridesAnEarlierOne(t *testing.T) {
	got, _ := Parse(write(t, "A=1\nA=2\n"))
	if got["A"] != "2" {
		t.Fatalf("A = %q", got["A"])
	}
}

func TestAMalformedLineNamesFileAndLineButNeverTheValue(t *testing.T) {
	cases := map[string]string{
		"no equals":      "OK=1\nsuper-secret-token\n",
		"bad key":        "OK=1\n1BAD=super-secret-token\n",
		"dash in key":    "OK=1\nA-B=super-secret-token\n",
		"empty key":      "OK=1\n=super-secret-token\n",
		"open quote":     "OK=1\nA=\"super-secret-token\n",
		"mismatch quote": "OK=1\nA='super-secret-token\"\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			p := write(t, body)
			_, err := Parse(p)
			if err == nil {
				t.Fatal("want error")
			}
			if !strings.Contains(err.Error(), p+":2") {
				t.Errorf("error %q does not name file and line 2", err)
			}
			if strings.Contains(err.Error(), "super-secret-token") {
				t.Errorf("error leaks the value: %q", err)
			}
		})
	}
}

func TestACarriageReturnLineEndingIsTolerated(t *testing.T) {
	got, err := Parse(write(t, "A=1\r\nB=\"2\"\r\n"))
	if err != nil || got["A"] != "1" || got["B"] != "2" {
		t.Fatalf("got %v, %v", got, err)
	}
}
