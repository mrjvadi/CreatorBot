package natspayclient

import (
	"context"
	"errors"
	"math"
	"testing"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
)

func TestNanoConversionIsExactOrRefused(t *testing.T) {
	p, err := nano(0.5)
	if err != nil || p.Minor() != 500_000_000 || p.Asset() != moneyv1.AssetTON {
		t.Fatalf("nano(0.5) = %d %s %v", p.Minor(), p.Asset(), err)
	}
	for _, amt := range []float64{0, -1, math.NaN(), math.Inf(1), 0.0000000001} {
		if _, err := nano(amt); err == nil {
			t.Errorf("amount %v accepted", amt)
		}
	}
}

func TestDeductRequiresIdempotencyKey(t *testing.T) {
	c := New(nil, nil, Config{ServiceID: "botmanager"})
	if _, err := c.Deduct(context.Background(), 7, 1, "svc", ""); err == nil {
		t.Fatal("missing idempotency key accepted")
	}
	if err := c.Credit(context.Background(), 7, 1, "", ""); err == nil {
		t.Fatal("missing credit reference accepted")
	}
}

func TestInvoicesAreExplicitlyUnsupported(t *testing.T) {
	c := New(nil, nil, Config{ServiceID: "botmanager"})
	if _, err := c.CreateInvoice(context.Background(), 7, 1, "x"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("CreateInvoice err = %v", err)
	}
	if _, err := c.InvoiceStatus(context.Background(), 7, "x"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("InvoiceStatus err = %v", err)
	}
}

func TestClassifyFundsRefusal(t *testing.T) {
	err := &errorsv1.Error{Code: errorsv1.CodeFailedPrecondition, Message: "insufficient funds"}
	if !IsInsufficientBalance(classify(err)) {
		t.Fatal("funds refusal not classified")
	}
	if IsInsufficientBalance(classify(errors.New("boom"))) {
		t.Fatal("unrelated error classified as funds")
	}
}
