package auth

import (
	"context"
	"strings"
	"testing"
)

const secret = "a-master-secret-only-central-services-hold"

var ctx = context.Background()

type liveInstances map[string]bool

func (l liveInstances) IsLive(_ context.Context, id string) bool { return l[id] }

func TestAValidKeyIsAccepted(t *testing.T) {
	a := New(secret, nil)
	key := ComputeServiceKey(secret, "botmanager")

	if !a.Authorize(ctx, "botmanager", key, 1) {
		t.Fatal("a service presenting the right key must be authorized")
	}
}

// TestNamingYourselfIsNotEnough is the regression test for the hole botpay's
// own comment describes: the responder once checked only that ServiceID was a
// known string, so calling yourself "botmanager" was sufficient to mint or
// drain a balance.
func TestNamingYourselfIsNotEnough(t *testing.T) {
	a := New(secret, nil)

	for _, key := range []string{"", "botmanager", "guess", "0000000000000000"} {
		if a.Authorize(ctx, "botmanager", key, 1) {
			t.Errorf("service key %q must not be accepted", key)
		}
	}
}

func TestAKeyForOneServiceDoesNotWorkForAnother(t *testing.T) {
	a := New(secret, nil)
	adsKey := ComputeServiceKey(secret, "ads-bot")

	if a.Authorize(ctx, "botmanager", adsKey, 1) {
		t.Fatal("a key is bound to the service it was derived for")
	}
	if !a.Authorize(ctx, "ads-bot", adsKey, 1) {
		t.Fatal("the key must work for its own service")
	}
}

func TestADifferentMasterSecretProducesADifferentKey(t *testing.T) {
	if ComputeServiceKey(secret, "botmanager") == ComputeServiceKey("other-secret", "botmanager") {
		t.Fatal("rotating the master secret must invalidate every derived key")
	}
}

// ── fail closed ────────────────────────────────────────────────────────────

func TestNoMasterSecretRefusesEverything(t *testing.T) {
	// Treating "no secret configured" as "no checking needed" is how a silent
	// misconfiguration reopens the original hole. It is the same fail-open
	// shape that made member-bot accept unauthenticated requests.
	a := New("", nil)

	if a.Configured() {
		t.Fatal("an unconfigured authorizer must not claim otherwise")
	}
	// Even a key that would be correct under some secret is refused.
	if a.Authorize(ctx, "botmanager", ComputeServiceKey(secret, "botmanager"), 1) {
		t.Fatal("with no master secret, every request must be refused")
	}
	if a.Authorize(ctx, "botmanager", "", 1) {
		t.Fatal("with no master secret, every request must be refused")
	}
	if !strings.Contains(a.Describe(), "REFUSING ALL") {
		t.Fatalf("Describe() = %q: an operator must be able to see this state", a.Describe())
	}
}

func TestAnEmptyServiceIDIsRefused(t *testing.T) {
	a := New(secret, nil)
	// The empty string has a valid HMAC like anything else; it must still be
	// refused, because an unnamed caller cannot be held to anything.
	if a.Authorize(ctx, "", ComputeServiceKey(secret, ""), 1) {
		t.Fatal("an unnamed service must be refused")
	}
}

func TestWhitespaceInAServiceIDIsRefused(t *testing.T) {
	a := New(secret, nil)
	for _, id := range []string{"bot manager", "botmanager\n", "\tbotmanager"} {
		if a.Authorize(ctx, id, ComputeServiceKey(secret, id), 1) {
			t.Errorf("service id %q must be refused", id)
		}
	}
}

// ── per-customer bot instances ─────────────────────────────────────────────

func TestALiveBotInstanceIsAccepted(t *testing.T) {
	a := New(secret, liveInstances{"bot_42": true})
	key := ComputeServiceKey(secret, "bot_42")

	if !a.Authorize(ctx, "bot_42", key, 1) {
		t.Fatal("a live instance with a valid key must be authorized")
	}
}

func TestAStoppedBotInstanceCannotSpendEvenWithAValidKey(t *testing.T) {
	// A product container runs on a machine the platform does not fully
	// control. Its key alone must not outlive its subscription.
	a := New(secret, liveInstances{"bot_42": false})
	key := ComputeServiceKey(secret, "bot_42")

	if a.Authorize(ctx, "bot_42", key, 1) {
		t.Fatal("an instance that is no longer live must not be able to spend")
	}
}

func TestBotInstancesAreRefusedWhenNothingCanCheckThem(t *testing.T) {
	// If the validator is missing there is no way to know whether an instance
	// is live, and "unknown" must not read as "fine".
	a := New(secret, nil)
	if a.Authorize(ctx, "bot_42", ComputeServiceKey(secret, "bot_42"), 1) {
		t.Fatal("without a validator a per-customer bot must be refused")
	}
	if !strings.Contains(a.Describe(), "REFUSED") {
		t.Fatalf("Describe() = %q: this state must be visible", a.Describe())
	}
}

func TestACentralServiceIsNotCheckedAgainstInstances(t *testing.T) {
	// Only `bot_` callers are instances; a central service must not be refused
	// merely because it is absent from that map.
	a := New(secret, liveInstances{})
	if !a.Authorize(ctx, "revenue-service", ComputeServiceKey(secret, "revenue-service"), 1) {
		t.Fatal("a central service must not be treated as a bot instance")
	}
}

// ── the optional allowlist ─────────────────────────────────────────────────

func TestWithoutAnAllowlistAnyHolderOfTheSecretIsAccepted(t *testing.T) {
	// botpay hard-coded a switch of known services, and forgetting to add
	// "ads-bot" to it caused a real outage. A valid HMAC already proves the
	// caller holds the master secret, so a new service works without a code
	// change here.
	a := New(secret, nil)
	if !a.Authorize(ctx, "a-service-that-did-not-exist-yesterday",
		ComputeServiceKey(secret, "a-service-that-did-not-exist-yesterday"), 1) {
		t.Fatal("a new service holding the secret must work without editing this file")
	}
}

func TestAnAllowlistNarrowsItWhenAskedFor(t *testing.T) {
	a := New(secret, nil, "botmanager", "ads-bot")

	if !a.Authorize(ctx, "botmanager", ComputeServiceKey(secret, "botmanager"), 1) {
		t.Fatal("a listed service must be accepted")
	}
	if a.Authorize(ctx, "revenue-service", ComputeServiceKey(secret, "revenue-service"), 1) {
		t.Fatal("an unlisted service must be refused when a list is configured")
	}
}

func TestAnAllowlistDoesNotBypassTheKey(t *testing.T) {
	a := New(secret, nil, "botmanager")
	if a.Authorize(ctx, "botmanager", "wrong", 1) {
		t.Fatal("being on the list must not substitute for holding the key")
	}
}
