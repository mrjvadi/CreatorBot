package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/identity"
)

func as(id string) context.Context { return identity.WithSigner(context.Background(), id) }

func TestAVerifiedAllowedCallerPasses(t *testing.T) {
	a := New("creator")
	if err := a.Check(as("creator"), "creator"); err != nil {
		t.Fatalf("Check = %v, want nil", err)
	}
}

func TestAForgedClaimIsUnauthenticated(t *testing.T) {
	a := New("creator")
	if err := a.Check(as("wallet"), "creator"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("Check = %v, want ErrUnauthenticated", err)
	}
}

func TestAVerifiedServiceNotInTheAllowedSetIsDenied(t *testing.T) {
	a := New("creator")
	if err := a.Check(as("wallet"), "wallet"); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("Check = %v, want ErrNotAllowed", err)
	}
}

func TestAProductInstanceIsNeverACaller(t *testing.T) {
	a := New("bot_123")
	if err := a.Check(as("bot_123"), "bot_123"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("Check = %v, want ErrUnauthenticated", err)
	}
}

func TestEmptyOrMalformedIdIsUnauthenticated(t *testing.T) {
	a := New("creator")
	for _, id := range []string{"", "cre ator"} {
		if err := a.Check(as(id), id); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("Check(%q) = %v, want ErrUnauthenticated", id, err)
		}
	}
}

func TestAllowedCallersAreTrimmedAndBlanksIgnored(t *testing.T) {
	a := New(" creator ", "", "  ")
	if err := a.Check(as("creator"), "creator"); err != nil {
		t.Fatalf("Check = %v, want nil", err)
	}
}
