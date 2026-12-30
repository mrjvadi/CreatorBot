package run

import (
	"errors"
	"fmt"
	"testing"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

func TestTheExitCodeFollowsTheErrorThatCausedIt(t *testing.T) {
	cause := errors.New("boom")
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"nothing wrong", nil, productv1.ExitOK},
		{"a plain error may be retried", cause, productv1.ExitFailure},
		{"a final error carries its code", Fail(productv1.ExitConfigInvalid, cause), productv1.ExitConfigInvalid},
		{"a wrapped final error keeps its code", fmt.Errorf("while starting: %w", Failf(productv1.ExitUnsupported, "no")), productv1.ExitUnsupported},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Code(c.err); got != c.want {
				t.Fatalf("Code = %d, want %d", got, c.want)
			}
		})
	}
	if err := Fail(78, cause); !errors.Is(err, cause) || err.Error() != "boom" {
		t.Fatalf("the cause must stay reachable: %v", err)
	}
}
