package run

import (
	"errors"
	"fmt"
	"testing"
	"time"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/products/kit/migrate"
)

func TestParseThroughIsDecimal(t *testing.T) {
	for in, want := range map[string]int{"0014": 14, "14": 14, "0008": 8, "0009": 9, "\t0010": 10, "0001": 1} {
		got, err := ParseThrough(in)
		if err != nil || got != want {
			t.Errorf("ParseThrough(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "0", "-3", "abc", "0x10", "1.5"} {
		if _, err := ParseThrough(in); err == nil {
			t.Errorf("ParseThrough(%q) must be refused", in)
		}
	}
}

func TestEachMigrateOutcomeHasItsOwnExitCode(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{nil, productv1.ExitOK},
		{migrate.ErrBusy, productv1.ExitMigrateBusy},
		{fmt.Errorf("x: %w", migrate.ErrBusy), productv1.ExitMigrateBusy},
		{migrate.ErrNeedsBaseline, productv1.ExitFailure},
		{migrate.ErrLint, productv1.ExitFailure},
		{errors.New("syntax error"), productv1.ExitFailure},
	}
	for _, c := range cases {
		if got := report(quiet, "up", migrate.Result{}, c.err); got != c.want {
			t.Errorf("%v: %d, want %d", c.err, got, c.want)
		}
	}
}

func TestByHandTheOnlyRequiredVariableIsTheDSN(t *testing.T) {
	t.Setenv(productv1.EnvProduct, "")
	t.Setenv(productv1.EnvMigrateDSN, "")
	t.Setenv(productv1.EnvMigrateLockTimeout, "")
	if _, err := migrateConfig("guardian", []string{"status"}); err == nil {
		t.Fatal("no DSN accepted")
	}
	t.Setenv(productv1.EnvMigrateDSN, "postgres://x")
	c, err := migrateConfig("guardian", []string{"status"})
	if err != nil || c.Product != "guardian" || c.LockTimeout != productv1.DefaultMigrateLockTimeout {
		t.Fatalf("%+v %v", c, err)
	}
	t.Setenv(productv1.EnvMigrateLockTimeout, "90s")
	if c, err = migrateConfig("guardian", []string{"status"}); err != nil || c.LockTimeout != 90*time.Second {
		t.Fatalf("%+v %v", c, err)
	}
	t.Setenv(productv1.EnvMigrateLockTimeout, "1h")
	if _, err = migrateConfig("guardian", []string{"status"}); err == nil {
		t.Fatal("an hour-long lock wait accepted")
	}
}

func TestAnUnknownMigrateCommandIsAUsageError(t *testing.T) {
	if got := dispatch(t.Context(), quiet, &migrate.Runner{}, "guardiand", []string{"nope"}); got != productv1.ExitConfigInvalid {
		t.Fatalf("code %d", got)
	}
	if got := baseline(t.Context(), quiet, &migrate.Runner{}, "guardiand", []string{"--through", "abc"}); got != productv1.ExitConfigInvalid {
		t.Fatalf("code %d", got)
	}
}
