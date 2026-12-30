package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// tonDeposits is step 11: a customer's TON top-up is credited by the deposit
// watcher with no operator click, and the cases that must NOT be credited
// stay pending or unmatched. The chain is faketon (FAKETON_URL).
func (r *runner) tonDeposits(ctx context.Context) error {
	base := env("FAKETON_URL", "http://127.0.0.1:58091")
	userParty := walletv1.Party{Kind: walletv1.PartyUser, ID: strings.TrimPrefix(r.user, "user:")}

	newTopup := func(ton int64) (creatorv1.Topup, error) {
		return natsx.Request[creatorv1.TopupRequest, creatorv1.Topup](ctx, r.nc, creatorv1.SubjTopup, creatorv1.TopupRequest{
			Caller: r.caller, User: r.user, Amount: creatorv1.Money{Asset: string(moneyv1.AssetTON), Minor: ton},
			Method: "ton", Reference: "e2e",
		})
	}
	send := func(value int64, comment string, bounced bool) (string, error) {
		body, _ := json.Marshal(map[string]any{"value": fmt.Sprint(value), "comment": comment, "bounced": bounced})
		resp, err := http.Post(base+"/_admin/transfer", "application/json", bytes.NewReader(body))
		if err != nil {
			return "", fmt.Errorf("faketon: %w", err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out struct{ Hash string }
		if resp.StatusCode != 200 || json.Unmarshal(raw, &out) != nil {
			return "", fmt.Errorf("faketon: status %d: %s", resp.StatusCode, raw)
		}
		h, err := base64.StdEncoding.DecodeString(out.Hash)
		if err != nil {
			return "", err
		}
		return hex.EncodeToString(h), nil
	}
	state := func(id int64) (creatorv1.Topup, error) {
		list, err := natsx.Request[creatorv1.ForUser, creatorv1.TopupList](ctx, r.nc, creatorv1.SubjTopups, creatorv1.ForUser{Caller: r.caller, User: r.user})
		if err != nil {
			return creatorv1.Topup{}, err
		}
		for _, t := range list.Items {
			if t.ID == id {
				return t, nil
			}
		}
		return creatorv1.Topup{}, fmt.Errorf("top-up %d not in the user's list", id)
	}
	outcome := func(hash string) string {
		var o string
		if err := r.pg.QueryRow(ctx, `select outcome from ton_deposits where tx_hash = $1`, hash).Scan(&o); err != nil {
			return ""
		}
		return o
	}
	waitOutcome := func(hash, want string) error {
		deadline := time.Now().Add(60 * time.Second)
		for {
			if o := outcome(hash); o == want {
				return nil
			} else if o != "" && o != "pending_credit" {
				return fmt.Errorf("tx %s…: outcome %q, want %q", hash[:8], o, want)
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("tx %s…: no %q outcome within 60s (creatord logs: docker logs devstack-creatord | grep ton)", hash[:8], want)
			}
			time.Sleep(time.Second)
		}
	}

	chainParty := walletv1.Party{Kind: walletv1.PartyExternal, ID: "ton"}

	// A. exact amount, memo from the created request: credited, no operator.
	before, err := r.balance(ctx, userParty)
	if err != nil {
		return err
	}
	chainBefore, err := r.balance(ctx, chainParty)
	if err != nil {
		return fmt.Errorf("read chain:ton through external:ton: %w", err)
	}
	t1, err := newTopup(2 * oneTON)
	if err != nil {
		return fmt.Errorf("create top-up: %w", err)
	}
	if !strings.HasPrefix(t1.Memo, "TP-") || len(t1.Memo) != 3+8 {
		return fmt.Errorf("top-up memo %q is not TP-<8 Crockford chars>", t1.Memo)
	}
	step(11, "top-up %d created, memo %s; sending 2 TON to the fake chain with that memo", t1.ID, t1.Memo)
	h1, err := send(2*oneTON, t1.Memo, false)
	if err != nil {
		return err
	}
	if err := waitOutcome(h1, "credited"); err != nil {
		return err
	}
	after, err := r.balance(ctx, userParty)
	if err != nil {
		return err
	}
	if after-before != 2*oneTON {
		return fmt.Errorf("balance rose by %d, want exactly %d", after-before, 2*oneTON)
	}
	if got, err := state(t1.ID); err != nil || got.State != "approved" || got.DecidedBy != "tonwatch" {
		return fmt.Errorf("top-up %d state %+v err %v, want approved by tonwatch", t1.ID, got, err)
	}
	step(11, "A: balance %s -> %s, request approved by tonwatch, no operator action", ton(before), ton(after))
	// The money came from the outside world, not from thin air: chain:ton went down by exactly that.
	if chainAfter, err := r.balance(ctx, chainParty); err != nil || chainAfter-chainBefore != -2*oneTON {
		return fmt.Errorf("chain:ton moved by %d (err %v), want %d: an automatic top-up must be taken from the chain account", chainAfter-chainBefore, err, -2*oneTON)
	}
	step(11, "A: chain:ton went down by 2 TON (the credit is backed by a deposit, not minted from the treasury)")

	// B. the same transfer again (a second payment for a paid request): not credited twice.
	h1b, err := send(2*oneTON, strings.ToUpper(t1.Memo), false)
	if err != nil {
		return err
	}
	if err := waitOutcome(h1b, "already_decided"); err != nil {
		return err
	}
	if again, _ := r.balance(ctx, userParty); again != after {
		return fmt.Errorf("a second payment for a paid request changed the balance: %s", ton(again))
	}
	step(11, "B: a second payment for the same request is recorded already_decided, balance unchanged")

	// C. underpay stays pending, flagged for the operator.
	t2, err := newTopup(2 * oneTON)
	if err != nil {
		return err
	}
	h2, err := send(oneTON, t2.Memo, false)
	if err != nil {
		return err
	}
	if err := waitOutcome(h2, "underpaid"); err != nil {
		return err
	}
	got, err := state(t2.ID)
	if err != nil {
		return err
	}
	if got.State != "pending" || got.Note == "" {
		return fmt.Errorf("underpaid top-up: state %q note %q, want pending with a note", got.State, got.Note)
	}
	if now, _ := r.balance(ctx, userParty); now != after {
		return fmt.Errorf("an underpayment changed the balance: %s", ton(now))
	}
	step(11, "C: underpay (1 of 2 TON) stays pending with a note; balance unchanged")

	// D. no memo, unknown memo, bounced: recorded, never credited.
	hNone, err := send(oneTON, "", false)
	if err != nil {
		return err
	}
	hUnknown, err := send(oneTON, "TP-00000000-0000-4000-8000-000000000000", false)
	if err != nil {
		return err
	}
	hBounce, err := send(2*oneTON, t2.Memo, true)
	if err != nil {
		return err
	}
	for h, want := range map[string]string{hNone: "no_memo", hUnknown: "unknown_memo", hBounce: "bounced"} {
		if err := waitOutcome(h, want); err != nil {
			return err
		}
	}
	if got, _ := state(t2.ID); got.State != "pending" {
		return fmt.Errorf("top-up %d is %q after a bounced transfer, want pending", t2.ID, got.State)
	}
	if now, _ := r.balance(ctx, userParty); now != after {
		return fmt.Errorf("an unmatched deposit changed the balance: %s", ton(now))
	}
	step(11, "D: no memo, unknown memo and bounced transfers are recorded and not credited")

	// Leave the stack tidy for the next run: the operator turns the underpaid request down.
	if _, err := natsx.Request[creatorv1.DecideTopup, creatorv1.Topup](ctx, r.nc, creatorv1.SubjAdminTopupDecide,
		creatorv1.DecideTopup{Caller: r.caller, ID: t2.ID, Approve: false, By: "e2e", Note: "underpaid on chain"}); err != nil {
		return fmt.Errorf("reject the underpaid top-up: %w", err)
	}
	step(11, "TON deposit watcher: PASS")
	return r.tonReconcile(ctx, base)
}

// tonReconcile is the second half of step 11: the reconciler compares the
// deposit address's balance with the ledger, the operator list shows it, and a
// chain that holds less than the ledger owes is flagged.
func (r *runner) tonReconcile(ctx context.Context, base string) error {
	type row struct {
		ID                                 int64
		Status                             string
		OnChain, Credited, Unmatched, Diff int64
		Tolerance, Shortfall               int64
	}
	last := func() (row, bool) {
		var x row
		err := r.pg.QueryRow(ctx, `select id, status, onchain_nano, credited_nano, unmatched_nano, difference_nano, tolerance_nano, shortfall_nano
			from ton_reconciliations order by id desc limit 1`).Scan(&x.ID, &x.Status, &x.OnChain, &x.Credited, &x.Unmatched, &x.Diff, &x.Tolerance, &x.Shortfall)
		return x, err == nil
	}
	// waitFresh waits for a run that started after this call, with the wanted status.
	waitFresh := func(want string) (row, error) {
		prev, _ := last()
		deadline := time.Now().Add(60 * time.Second)
		for {
			if x, ok := last(); ok && x.ID > prev.ID+1 && x.Status == want {
				return x, nil
			} else if ok && x.ID > prev.ID+1 && x.Status != want && time.Now().After(deadline.Add(-40*time.Second)) {
				// two fresh runs and still not the wanted word
				return x, fmt.Errorf("reconciliation says %q (%+v), want %q", x.Status, x, want)
			}
			if time.Now().After(deadline) {
				return row{}, fmt.Errorf("no fresh %q reconciliation within 60s (docker logs devstack-creatord | grep reconcil)", want)
			}
			time.Sleep(time.Second)
		}
	}
	faketon := func(body string) error {
		resp, err := http.Post(base+"/_admin/balance", "application/json", strings.NewReader(body))
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return fmt.Errorf("faketon balance: status %d", resp.StatusCode)
		}
		return nil
	}
	list := func() (creatorv1.DepositList, error) {
		return natsx.Request[creatorv1.DepositsRequest, creatorv1.DepositList](ctx, r.nc, creatorv1.SubjAdminDeposits,
			creatorv1.DepositsRequest{Caller: r.caller, Outcome: creatorv1.DepositNotCredited, Limit: 50})
	}

	// E. everything the chain holds is credited, unmatched or fees.
	ok, err := waitFresh("ok")
	if err != nil {
		return err
	}
	if ok.Credited <= 0 || ok.Unmatched <= 0 || ok.Diff > ok.Tolerance || -ok.Diff > ok.Tolerance {
		return fmt.Errorf("reconciliation %+v: want credited and unmatched > 0 and |difference| within the tolerance", ok)
	}
	chain, err := r.balance(ctx, walletv1.Party{Kind: walletv1.PartyExternal, ID: "ton"})
	if err != nil || -chain != ok.Credited {
		return fmt.Errorf("wallet says chain:ton owes %d (err %v) but the reconciler read credited %d", -chain, err, ok.Credited)
	}
	dl, err := list()
	if err != nil || dl.Reconcile == nil || dl.Total < 5 || !dl.Watching {
		return fmt.Errorf("operator deposit list: %+v err %v", dl, err)
	}
	for _, d := range dl.Items {
		if d.Outcome == creatorv1.DepositCredited {
			return fmt.Errorf("the not_credited filter returned a credited deposit %s", d.Hash)
		}
	}
	step(11, "E: on-chain %s, credited %s, unmatched %s, difference %s (tolerance %s): ok; %d unmatched deposits listed",
		ton(ok.OnChain), ton(ok.Credited), ton(ok.Unmatched), ton(ok.Diff), ton(ok.Tolerance), dl.Total)

	// F. the chain holds less than the ledger owes: flagged, and visible to the operator.
	if err := faketon(`{"balance":"0"}`); err != nil {
		return err
	}
	// Restore the balance E saw, not offset 0: a faketon that was ever
	// recreated lost its history, and a balance set by hand must survive this test.
	restore := fmt.Sprintf(`{"balance":"%d"}`, ok.OnChain)
	defer func() { _ = faketon(restore) }()
	bad, err := waitFresh("shortfall")
	if err != nil {
		return err
	}
	if bad.Shortfall < ok.Credited-bad.OnChain-1 || bad.Shortfall <= bad.Tolerance {
		return fmt.Errorf("shortfall %+v is not credited - on-chain beyond the tolerance", bad)
	}
	dl, err = list()
	if err != nil || dl.Reconcile == nil || dl.Reconcile.Status != creatorv1.ReconcileShortfall || dl.Reconcile.Shortfall != bad.Shortfall {
		return fmt.Errorf("operator list does not show the shortfall: %+v err %v", dl.Reconcile, err)
	}
	step(11, "F: chain forced to 0 while the ledger owes %s: flagged shortfall %s (operator list agrees)", ton(bad.Credited), ton(bad.Shortfall))

	// Put the chain back; the next run is clean again, so a re-run starts from a healthy stack.
	if err := faketon(restore); err != nil {
		return err
	}
	if _, err := waitFresh("ok"); err != nil {
		return fmt.Errorf("after restoring the chain: %w", err)
	}
	step(11, "G: chain restored, reconciliation ok again")
	step(11, "TON reconciliation: PASS")
	return nil
}
