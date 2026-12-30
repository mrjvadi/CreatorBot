package errorsv1

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

func TestRetryableDefaultsFromCode(t *testing.T) {
	cases := map[Code]bool{
		CodeUnavailable:        true,
		CodeResourceExhausted:  true,
		CodeConflict:           true,
		CodeInvalidArgument:    false,
		CodeNotFound:           false,
		CodeFailedPrecondition: false,
		CodeInternal:           false,
		// A timed-out call is not retried automatically: only the caller knows
		// whether the operation was idempotent.
		CodeDeadlineExceeded: false,
	}
	for code, want := range cases {
		if got := New(code, "x").Retryable; got != want {
			t.Errorf("%s: Retryable = %v, want %v", code, got, want)
		}
	}
}

func TestWithRetryableOverridesDefault(t *testing.T) {
	e := New(CodeUnavailable, "dependency down").WithRetryable(false)
	if e.Retryable {
		t.Fatal("explicit override must win over the code default")
	}
	if IsRetryable(e) {
		t.Fatal("IsRetryable must honour the override")
	}
}

func TestWithDetailDoesNotMutateOriginal(t *testing.T) {
	base := New(CodeFailedPrecondition, "insufficient balance").WithDetail("asset", "TON")
	derived := base.WithDetail("account", "acc_1")

	if _, ok := base.Details["account"]; ok {
		t.Fatal("WithDetail must return a copy, not mutate the receiver")
	}
	if derived.Details["asset"] != "TON" || derived.Details["account"] != "acc_1" {
		t.Fatalf("derived lost details: %+v", derived.Details)
	}
}

func TestErrorsIsMatchesOnCode(t *testing.T) {
	err := error(New(CodeNotFound, "account acc_1 does not exist"))
	if !errors.Is(err, New(CodeNotFound, "")) {
		t.Fatal("errors.Is must match on code alone")
	}
	if errors.Is(err, New(CodeInternal, "")) {
		t.Fatal("errors.Is must not match a different code")
	}
}

func TestWrapKeepsCauseReachableButUnserialized(t *testing.T) {
	cause := fmt.Errorf("pq: connection refused")
	err := Wrap(CodeUnavailable, "cannot reach ledger store", cause)

	if !errors.Is(err, cause) {
		t.Fatal("the cause must stay reachable through errors.Is")
	}

	raw, mErr := json.Marshal(err)
	if mErr != nil {
		t.Fatalf("Marshal: %v", mErr)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if _, present := decoded["cause"]; present {
		t.Fatal("the cause must never cross a service boundary")
	}
	for _, v := range decoded {
		if s, ok := v.(string); ok && s == cause.Error() {
			t.Fatal("internal cause text leaked into the wire form")
		}
	}
}

func TestCodeOfClassifiesForeignErrors(t *testing.T) {
	if got := CodeOf(nil); got != "" {
		t.Fatalf("CodeOf(nil) = %q, want empty", got)
	}
	if got := CodeOf(fmt.Errorf("something from a library")); got != CodeInternal {
		t.Fatalf("an unknown error must classify as internal, got %q", got)
	}
	if got := CodeOf(New(CodeConflict, "x")); got != CodeConflict {
		t.Fatalf("CodeOf = %q, want %q", got, CodeConflict)
	}
}

func TestForeignErrorIsNeverRetried(t *testing.T) {
	if IsRetryable(fmt.Errorf("unknown failure")) {
		t.Fatal("an error of unknown origin must not be retried automatically")
	}
	if IsRetryable(nil) {
		t.Fatal("nil is not retryable")
	}
}

func TestWrappedErrorStillClassifies(t *testing.T) {
	inner := New(CodeConflict, "version mismatch")
	outer := fmt.Errorf("applying entry: %w", inner)

	if got := CodeOf(outer); got != CodeConflict {
		t.Fatalf("CodeOf through a wrap = %q, want %q", got, CodeConflict)
	}
	if !IsRetryable(outer) {
		t.Fatal("IsRetryable must see through a fmt wrap")
	}
}

// ── the reply envelope ─────────────────────────────────────────────────────

func TestAnEmptyEnvelopeIsAFailureNotAnEmptySuccess(t *testing.T) {
	// A responder that answers with neither a result nor an error has said
	// something this contract does not describe. Treating it as success would
	// hand the caller a zero value it would go on to use.
	var empty Reply[int]
	if _, err := empty.Unpack(); err == nil {
		t.Fatal("an envelope carrying neither must not unpack as success")
	}
}

func TestAnEnvelopeRoundTrips(t *testing.T) {
	type result struct {
		N int `json:"n"`
	}

	for name, in := range map[string]Reply[result]{
		"a result": Ok(result{N: 7}),
		"an error": Fail[result](New(CodeNotFound, "no such thing").WithReason("gone")),
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := json.Marshal(in)
			if err != nil {
				t.Fatal(err)
			}
			var out Reply[result]
			if err := json.Unmarshal(raw, &out); err != nil {
				t.Fatal(err)
			}
			got, gotErr := out.Unpack()
			want, wantErr := in.Unpack()
			if (gotErr == nil) != (wantErr == nil) {
				t.Fatalf("error survival differs: %v vs %v", gotErr, wantErr)
			}
			if gotErr != nil {
				if CodeOf(gotErr) != CodeOf(wantErr) {
					t.Errorf("code came back as %q", CodeOf(gotErr))
				}
				if Reason(gotErr) != Reason(wantErr) {
					t.Errorf("reason came back as %q, want %q", Reason(gotErr), Reason(wantErr))
				}
				return
			}
			if got != want {
				t.Errorf("result came back as %+v", got)
			}
		})
	}
}

func TestAReasonSeparatesRefusalsThatShareACode(t *testing.T) {
	// Several quite different refusals share CodeFailedPrecondition. A caller
	// that had to tell them apart by message text would break the first time
	// someone reworded one.
	broke := New(CodeFailedPrecondition, "balance 3 TON is below the price of 5 TON").
		WithReason("insufficient_funds")
	settled := New(CodeFailedPrecondition, "hold purchase:42 was already captured").
		WithReason("hold_settled")

	if CodeOf(broke) != CodeOf(settled) {
		t.Fatal("premise wrong: these were chosen because they share a code")
	}
	if Reason(broke) == Reason(settled) {
		t.Fatal("the reason must separate them")
	}
	if Reason(errors.New("plain")) != "" {
		t.Error("an error that is not ours carries no reason")
	}
}

func TestWithReasonDoesNotMutateTheOriginal(t *testing.T) {
	base := New(CodeConflict, "clash")
	withReason := base.WithReason("duplicate")
	if Reason(base) != "" {
		t.Error("WithReason must return a copy")
	}
	if Reason(withReason) != "duplicate" {
		t.Error("the copy must carry the reason")
	}
}
