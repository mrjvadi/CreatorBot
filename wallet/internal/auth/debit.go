package auth

import (
	"fmt"
	"strings"
)

// DebitPolicy says which parties each service may take money FROM.
//
// The signed identity proves who a caller is; it says nothing about whose
// money that service may move. Without this, any provisioned service
// identity could debit any user or the treasury. Authentication is "who are
// you", this is "whose account may you draw on", and it is a second gate behind
// NATS' own per-subject permissions rather than a replacement for them.
//
// A rule is "kind:id" with an optional trailing "*": "user:*" is every user,
// "system:treasury" exactly the treasury party. A service with no rule may
// debit nothing, which includes per-customer bot instances.
type DebitPolicy struct {
	rules map[string][]string
}

// DefaultDebitSpec is what the wallet enforces when DEBIT_POLICY is not set.
//
// Taken from the real call sites: creator holds and releases user funds
// (purchase, renewal, refund), credits automatic TON deposits from the outside
// world (external:ton, the account chain:ton) and the other top-ups (card,
// manual) out of the treasury; ads takes
// the advertiser's budget from the user and pays out of, and refunds from, its
// own escrow; aigate holds and captures a user's money for AI use. Nothing else
// debits anyone.
const DefaultDebitSpec = "creator=user:*,system:treasury,external:ton;ads=user:*,system:ads;aigate=user:*;botmanager=user:*,system:revenue;apimanager=user:*,system:revenue"

// DefaultDebitPolicy is the policy built from DefaultDebitSpec.
func DefaultDebitPolicy() *DebitPolicy {
	p, err := ParseDebitPolicy(DefaultDebitSpec)
	if err != nil {
		panic(err) // a constant; covered by a test
	}
	return p
}

// ParseDebitPolicy reads "service=rule,rule;service=rule". An empty spec is an
// empty policy (nobody may debit). A malformed one is an error: a typo must
// stop the wallet starting, not quietly widen or narrow what is allowed.
func ParseDebitPolicy(spec string) (*DebitPolicy, error) {
	p := &DebitPolicy{rules: map[string][]string{}}
	for _, part := range strings.Split(spec, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		svc, list, ok := strings.Cut(part, "=")
		svc = strings.TrimSpace(svc)
		if !ok || svc == "" {
			return nil, fmt.Errorf("debit policy: %q is not service=rule[,rule]", part)
		}
		for _, r := range strings.Split(list, ",") {
			r = strings.TrimSpace(r)
			if r == "" {
				continue
			}
			if r == "*" || !strings.Contains(r, ":") && !strings.HasSuffix(r, "*") {
				return nil, fmt.Errorf("debit policy: rule %q for %s must be kind:id or kind:*", r, svc)
			}
			p.rules[svc] = append(p.rules[svc], r)
		}
	}
	return p, nil
}

// MayDebit reports whether service may take money from the party kind:id.
func (p *DebitPolicy) MayDebit(service, kind, id string) bool {
	if p == nil {
		return false
	}
	party := kind + ":" + id
	for _, r := range p.rules[service] {
		if pre, wild := strings.CutSuffix(r, "*"); wild {
			if strings.HasPrefix(party, pre) {
				return true
			}
		} else if party == r {
			return true
		}
	}
	return false
}

// Describe summarises the policy for the startup log: services and rule
// counts, never anything secret.
func (p *DebitPolicy) Describe() string {
	return fmt.Sprintf("debit policy for %d services", len(p.rules))
}
