package auth

import (
	"errors"
	"strings"
	"testing"
)

const secret = "master-secret"

func TestAValidKeyFromAnAllowedCallerPasses(t *testing.T) {
	a := New(secret, "creator")
	if err := a.Check("creator", ComputeServiceKey(secret, "creator")); err != nil {
		t.Fatalf("Check = %v, want nil", err)
	}
}

func TestAWrongKeyIsUnauthenticated(t *testing.T) {
	a := New(secret, "creator")
	err := a.Check("creator", ComputeServiceKey("other-secret", "creator"))
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("Check = %v, want ErrUnauthenticated", err)
	}
}

func TestAKeyForAnotherServiceIdIsUnauthenticated(t *testing.T) {
	a := New(secret, "creator")
	err := a.Check("creator", ComputeServiceKey(secret, "wallet"))
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("Check = %v, want ErrUnauthenticated", err)
	}
}

func TestAValidKeyFromAServiceNotInTheAllowedSetIsDeniedNotUnauthenticated(t *testing.T) {
	a := New(secret, "creator")
	err := a.Check("wallet", ComputeServiceKey(secret, "wallet"))
	if !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("Check = %v, want ErrNotAllowed", err)
	}
}

func TestABadKeyFromAServiceNotInTheAllowedSetLearnsNothingAboutTheSet(t *testing.T) {
	a := New(secret, "creator")
	err := a.Check("wallet", "garbage")
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("Check = %v, want ErrUnauthenticated", err)
	}
}

func TestAnEmptySecretRefusesEverything(t *testing.T) {
	a := New("", "creator")
	if a.Configured() {
		t.Fatal("Configured = true with an empty secret")
	}
	// The key an empty secret would compute is the one an attacker would try.
	if err := a.Check("creator", ComputeServiceKey("", "creator")); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("Check = %v, want ErrUnauthenticated", err)
	}
}

func TestAProductInstanceIsNeverACaller(t *testing.T) {
	a := New(secret, "bot_123")
	if err := a.Check("bot_123", ComputeServiceKey(secret, "bot_123")); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("Check = %v, want ErrUnauthenticated", err)
	}
}

func TestEmptyIdOrKeyIsUnauthenticated(t *testing.T) {
	a := New(secret, "creator")
	for _, c := range [][2]string{{"", "k"}, {"creator", ""}, {"cre ator", ComputeServiceKey(secret, "cre ator")}} {
		if err := a.Check(c[0], c[1]); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("Check(%q,%q) = %v, want ErrUnauthenticated", c[0], c[1], err)
		}
	}
}

func TestAllowedCallersAreTrimmedAndBlanksIgnored(t *testing.T) {
	a := New(secret, " creator ", "", "  ")
	if err := a.Check("creator", ComputeServiceKey(secret, "creator")); err != nil {
		t.Fatalf("Check = %v, want nil", err)
	}
}

func TestDescribeNeverContainsTheSecret(t *testing.T) {
	for _, a := range []*Authorizer{New(secret, "creator"), New(secret), New("")} {
		if strings.Contains(a.Describe(), secret) {
			t.Fatalf("Describe leaks the secret: %q", a.Describe())
		}
	}
}
