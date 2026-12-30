package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// financeRefund pays money back to who paid it. Three things must all be true:
// the person is named in PANEL_REFUND_ADMINS, the audit log accepted the
// request, and the wallet's cap and what is left of the original allow it (the
// wallet checks those itself, under a lock).
func (h *Hub) financeRefund(w http.ResponseWriter, r *http.Request, operator int64) {
	if !h.canRefund(operator) {
		fail(w, http.StatusForbidden, "you do not have this permission")
		return
	}
	money, ok := h.financeAdmin(w)
	if !ok {
		return
	}
	audit, ok := h.accessAdmin()
	if !ok {
		fail(w, http.StatusNotImplemented, "refunds need the audit log")
		return
	}
	var body struct {
		Amount string `json:"amount_ton"`
		Reason string `json:"reason"`
		Key    string `json:"key"`
	}
	if !decode(w, r, &body) {
		return
	}
	minor, err := tonFilter(body.Amount)
	reason := strings.TrimSpace(body.Reason)
	switch {
	case err != nil || minor <= 0:
		fail(w, http.StatusBadRequest, "a positive TON amount is required")
		return
	case reason == "" || utf8.RuneCountInString(reason) > walletv1.RefundReasonMax:
		fail(w, http.StatusBadRequest, "a reason of up to 500 characters is required")
		return
	case len(body.Key) < 8 || len(body.Key) > 100:
		fail(w, http.StatusBadRequest, "a request key is required")
		return
	}
	id := r.PathValue("id")
	before, err := money.LedgerTx(r.Context(), id)
	if err != nil {
		h.failFrom(w, err)
		return
	}
	actor := console.User(operator)
	line := func(ctx context.Context, action string, was, is map[string]any) error {
		e := creatorv1.PanelAuditEntry{Actor: actor, Action: action, Target: id}
		if was != nil {
			e.Before, _ = json.Marshal(was)
		}
		e.After, _ = json.Marshal(is)
		ctx, cancel := context.WithTimeout(ctx, accessTimeout)
		defer cancel()
		return audit.AddPanelAudit(ctx, e)
	}
	was := map[string]any{}
	if before.Refund != nil {
		was["refunded_ton"] = tonText(before.Refund.Refunded.Minor())
		was["available_ton"] = tonText(before.Refund.Available.Minor())
	}
	asked := map[string]any{"amount_ton": tonText(minor), "reason": reason, "key": body.Key}
	// No line in the log, no refund.
	if err := line(r.Context(), creatorv1.PanelAuditRefundRequest, was, asked); err != nil {
		h.log.Error("refund refused: audit log unavailable", "actor", operator, "tx", id, "err", err)
		fail(w, http.StatusServiceUnavailable, "the audit log is unavailable; nothing was refunded")
		return
	}
	done, err := money.Refund(r.Context(), walletv1.RefundRequest{
		TransactionID: id, Minor: minor, Key: "panel:" + body.Key, Actor: actor, Reason: reason,
	})
	result := map[string]any{"amount_ton": tonText(minor), "key": body.Key, "ok": err == nil}
	if err != nil {
		// A timeout is not a refusal: the money may have moved.
		result["code"], result["refusal"] = string(errorsv1.CodeOf(err)), errorsv1.Reason(err)
	} else {
		result["transaction_id"], result["replayed"] = done.Refund.TransactionID, done.Replayed
	}
	if aerr := line(context.WithoutCancel(r.Context()), creatorv1.PanelAuditRefundResult, nil, result); aerr != nil {
		h.log.Error("AUDIT LINE LOST", "actor", actor, "action", creatorv1.PanelAuditRefundResult, "tx", id, "result", result, "err", aerr)
	}
	if err != nil {
		h.failFrom(w, err)
		return
	}
	reply(w, http.StatusOK, done)
}
