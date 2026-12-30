package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
)

type refundConsole struct {
	*accessConsole
	sent []walletv1.RefundRequest
}

func (c *refundConsole) FinanceOverview(context.Context, walletv1.FinanceOverviewRequest) (walletv1.FinanceOverview, error) {
	return walletv1.FinanceOverview{}, nil
}
func (c *refundConsole) Ledger(context.Context, walletv1.LedgerRequest) (walletv1.LedgerReply, error) {
	return walletv1.LedgerReply{}, nil
}
func (c *refundConsole) LedgerTx(context.Context, string) (walletv1.LedgerTx, error) {
	return walletv1.LedgerTx{Refund: &walletv1.RefundState{Available: moneyv1.Amount{}}}, nil
}
func (c *refundConsole) Reconciliations(context.Context, int, int) (creatorv1.ReconciliationList, error) {
	return creatorv1.ReconciliationList{}, nil
}
func (c *refundConsole) Refund(_ context.Context, r walletv1.RefundRequest) (walletv1.RefundReply, error) {
	c.sent = append(c.sent, r)
	return walletv1.RefundReply{Refund: walletv1.Refund{TransactionID: "new-tx"}}, nil
}

func TestRefundNeedsTheOwnerAReasonAndTheAuditLog(t *testing.T) {
	h, access := accessHub(t)
	c := &refundConsole{accessConsole: access}
	h.h.cfg.Console = c
	const path = "/api/admin/finance/ledger/abc/refund"
	good := `{"amount_ton":"1.5","reason":"bot never started","key":"k1234567","actor":"user:1"}`

	for name, body := range map[string]string{
		"no reason": `{"amount_ton":"1","reason":"  ","key":"k1234567"}`,
		"no amount": `{"amount_ton":"0","reason":"x","key":"k1234567"}`,
		"negative":  `{"amount_ton":"-1","reason":"x","key":"k1234567"}`,
		"no key":    `{"amount_ton":"1","reason":"x"}`,
	} {
		if rec := post(h, testRefunder, path, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	expect(t, post(h, testOwner, path, good), http.StatusForbidden)
	access.down = true
	expect(t, post(h, testRefunder, path, good), http.StatusServiceUnavailable)
	if len(c.sent) != 0 {
		t.Fatalf("money moved: %+v", c.sent)
	}

	access.down, access.log = false, nil
	rec := post(h, testRefunder, path, good)
	// The body named an actor; the session's is what is used.
	expect(t, rec, http.StatusOK)
	if len(c.sent) != 1 {
		t.Fatalf("sent: %+v", c.sent)
	}
	got := c.sent[0]
	if got.Actor != "user:901" || got.Minor != 1_500_000_000 || got.Key != "panel:k1234567" || got.TransactionID != "abc" {
		t.Fatalf("%+v", got)
	}
	if len(access.log) != 2 || access.log[0].Action != creatorv1.PanelAuditRefundRequest || access.log[1].Action != creatorv1.PanelAuditRefundResult {
		t.Fatalf("audit: %+v", access.log)
	}
	var after map[string]any
	if json.Unmarshal(access.log[1].After, &after) != nil || after["ok"] != true || after["transaction_id"] != "new-tx" {
		t.Fatalf("%s", access.log[1].After)
	}
}
