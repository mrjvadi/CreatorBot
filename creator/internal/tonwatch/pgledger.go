package tonwatch

import (
	"context"

	"github.com/mrjvadi/creator/internal/store"
)

// PGLedger is the Ledger on creator's Postgres store.
type PGLedger struct{ S *store.Store }

func (l PGLedger) Cursor(ctx context.Context, account string) (Cursor, error) {
	c, err := l.S.TonCursor(ctx, account)
	return Cursor{LT: c.LT, Hash: c.Hash}, err
}

func (l PGLedger) SetCursor(ctx context.Context, account string, c Cursor) error {
	return l.S.SetTonCursor(ctx, account, store.TonCursor{LT: c.LT, Hash: c.Hash})
}

func (l PGLedger) RecordDeposit(ctx context.Context, d Deposit) (Deposit, bool, error) {
	got, created, err := l.S.RecordTonDeposit(ctx, store.TonDeposit{
		TxHash: d.TxHash, LT: d.LT, UTime: d.UTime, Source: d.Source, Amount: d.Amount,
		Comment: d.Comment, TopupID: d.TopupID, Outcome: d.Outcome, Detail: d.Detail,
	})
	if err != nil {
		return Deposit{}, false, err
	}
	return Deposit{TxHash: got.TxHash, LT: got.LT, UTime: got.UTime, Source: got.Source, Amount: got.Amount,
		Comment: got.Comment, TopupID: got.TopupID, Outcome: got.Outcome, Detail: got.Detail}, created, nil
}

func (l PGLedger) ResolveDeposit(ctx context.Context, txHash, outcome, detail string) error {
	return l.S.ResolveTonDeposit(ctx, txHash, outcome, detail)
}

func (l PGLedger) TopupByMemo(ctx context.Context, memo string) (store.Topup, error) {
	return l.S.TopupByMemo(ctx, memo)
}

func (l PGLedger) PendingCredits(ctx context.Context) ([]Deposit, error) {
	got, err := l.S.PendingTonCredits(ctx, 100)
	out := make([]Deposit, 0, len(got))
	for _, d := range got {
		out = append(out, Deposit{TxHash: d.TxHash, LT: d.LT, UTime: d.UTime, Source: d.Source, Amount: d.Amount,
			Comment: d.Comment, TopupID: d.TopupID, Outcome: d.Outcome, Detail: d.Detail})
	}
	return out, err
}

func (l PGLedger) TopupByID(ctx context.Context, id int64) (store.Topup, error) {
	return l.S.Topup(ctx, id)
}

func (l PGLedger) AnnotateTopup(ctx context.Context, id int64, note string) error {
	return l.S.AnnotateTopup(ctx, id, note)
}
