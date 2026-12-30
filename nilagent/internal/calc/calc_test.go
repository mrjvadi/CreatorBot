package calc

import (
	"strings"
	"testing"
)

func TestArithmetic(t *testing.T) {
	for in, want := range map[string]string{
		"1+2*3": "7", "(1+2)*3": "9", "-2^2": "-4", "2^3^2": "512", "10 % 3": "1", "sqrt(16)+abs(-1)": "5",
		"1,200 × 3": "3600", "7/2": "3.5", "log(1000)": "3", "round(pi*100)": "314",
	} {
		v, err := Eval(in)
		if err != nil || Format(v) != want {
			t.Errorf("%q = %v %v, want %s", in, v, err, want)
		}
	}
}

func TestAnythingElseIsRefused(t *testing.T) {
	for _, in := range []string{"", "1+", "os.Exit(1)", "a", "2**", "(1", "1/0", "sqrt 4", strings.Repeat("(", 400) + "1", strings.Repeat("-", 400) + "1"} {
		if v, err := Eval(in); err == nil {
			t.Errorf("%q = %v", in, v)
		}
	}
}
