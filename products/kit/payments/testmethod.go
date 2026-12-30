package payments

import (
	"context"
	"errors"

	"github.com/mrjvadi/products/kit/payments/gateway"
)

// TestResult is what «test the connection» found. It never moves money.
type TestResult struct {
	Supported bool // the provider has a way to check the keys
	OK        bool
	Message   string // the provider's refusal, safe for the owner
}

// TestMethod checks a method's stored credentials.
func (e *Engine) TestMethod(ctx context.Context, kind string) (TestResult, error) {
	m, err := e.Method(ctx, kind)
	if err != nil {
		return TestResult{}, err
	}
	g, _, err := e.gatewayFor(m)
	if errors.Is(err, ErrNotOffered) {
		return TestResult{}, nil // not a gateway
	}
	if err == nil {
		t, ok := g.(gateway.Tester)
		if !ok {
			return TestResult{}, nil
		}
		err = t.Test(ctx)
	}
	res := TestResult{Supported: true, OK: err == nil}
	var r *gateway.Refused
	if errors.As(err, &r) {
		res.Message = r.Msg
	}
	return res, nil
}
