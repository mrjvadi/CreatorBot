package ledger

import (
	"context"

	"github.com/mrjvadi/wallet/internal/money"
)

// InMemory adapts the in-memory Ledger to the context-taking interfaces the
// service layers declare.
//
// The pure Ledger deliberately knows nothing about contexts or cancellation —
// it is arithmetic over a map. This wrapper is the one place that gap is
// bridged, so a test can run the real policy and API code against an in-memory
// ledger without either side pretending to be something it is not.
type InMemory struct{ L *Ledger }

// Balance reads a projected balance.
func (m InMemory) Balance(_ context.Context, id AccountID) (money.Amount, error) {
	return m.L.Balance(id)
}

// Post applies a transaction.
func (m InMemory) Post(_ context.Context, tx Transaction) (PostResult, error) {
	return m.L.Post(tx)
}

// ByIdempotencyKey looks up what a key already produced.
func (m InMemory) ByIdempotencyKey(_ context.Context, key string) (Transaction, bool, error) {
	tx, ok := m.L.ByIdempotencyKey(key)
	return tx, ok, nil
}

// OpenAccount registers an account.
func (m InMemory) OpenAccount(_ context.Context, a Account) error { return m.L.OpenAccount(a) }

// Account reads an account.
func (m InMemory) Account(_ context.Context, id AccountID) (Account, error) {
	return m.L.Account(id)
}

// Balances reads several balances at once. An account that does not exist is
// omitted rather than being an error: a user who has never transacted holds
// nothing, which is not a failure.
func (m InMemory) Balances(_ context.Context, ids []AccountID) (map[AccountID]money.Amount, error) {
	out := make(map[AccountID]money.Amount, len(ids))
	for _, id := range ids {
		b, err := m.L.Balance(id)
		if err != nil {
			continue
		}
		out[id] = b
	}
	return out, nil
}
