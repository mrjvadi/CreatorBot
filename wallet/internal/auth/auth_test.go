package auth

import (
	"context"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/identity"
)

func as(id string) context.Context { return identity.WithSigner(context.Background(), id) }

type liveInstances map[string]bool

func (l liveInstances) IsLive(_ context.Context, id string) bool { return l[id] }

func TestAVerifiedServiceIsAccepted(t *testing.T) {
	a := New(nil)
	if !a.Authorize(as("botmanager"), "botmanager", 1) {
		t.Fatal("a verified service must be authorized")
	}
}

// Naming yourself is not enough: the claim must be the verified signer.
func TestNamingYourselfIsNotEnough(t *testing.T) {
	a := New(nil)
	for _, signer := range []string{"ads", "bot_9", "panel"} {
		if a.Authorize(as(signer), "botmanager", 1) {
			t.Errorf("signer %q claiming botmanager must be refused", signer)
		}
	}
}

func TestAnEmptyOrMalformedServiceIDIsRefused(t *testing.T) {
	a := New(nil)
	for _, id := range []string{"", "bot manager", "botmanager\n", "\tbotmanager"} {
		if a.Authorize(as(id), id, 1) {
			t.Errorf("service id %q must be refused", id)
		}
	}
}

func TestALiveBotInstanceIsAccepted(t *testing.T) {
	a := New(liveInstances{"bot_42": true})
	if !a.Authorize(as("bot_42"), "bot_42", 1) {
		t.Fatal("a live verified instance must be authorized")
	}
	if a.Authorize(as("bot_43"), "bot_42", 1) {
		t.Fatal("another instance claiming bot_42 must be refused")
	}
}

func TestAStoppedBotInstanceCannotSpend(t *testing.T) {
	a := New(liveInstances{"bot_42": false})
	if a.Authorize(as("bot_42"), "bot_42", 1) {
		t.Fatal("an instance that is no longer live must not be able to spend")
	}
}

func TestBotInstancesAreRefusedWhenNothingCanCheckThem(t *testing.T) {
	a := New(nil)
	if a.Authorize(as("bot_42"), "bot_42", 1) {
		t.Fatal("without a validator a per-customer bot must be refused")
	}
	if !strings.Contains(a.Describe(), "REFUSED") {
		t.Fatalf("Describe() = %q: this state must be visible", a.Describe())
	}
}

func TestACentralServiceIsNotCheckedAgainstInstances(t *testing.T) {
	a := New(liveInstances{})
	if !a.Authorize(as("revenue-service"), "revenue-service", 1) {
		t.Fatal("a central service must not be treated as a bot instance")
	}
}

func TestAnAllowlistNarrowsItWhenAskedFor(t *testing.T) {
	a := New(nil, "botmanager", "ads")
	if !a.Authorize(as("botmanager"), "botmanager", 1) {
		t.Fatal("a listed service must be accepted")
	}
	if a.Authorize(as("revenue-service"), "revenue-service", 1) {
		t.Fatal("an unlisted service must be refused when a list is configured")
	}
	if a.Authorize(as("ads"), "botmanager", 1) {
		t.Fatal("being on the list must not substitute for being the signer")
	}
}
