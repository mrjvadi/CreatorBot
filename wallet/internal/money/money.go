// Package money is a thin re-export of the ecosystem's money contract.
//
// The definitions moved to platform-contracts/money/v1 when creator arrived and
// needed to quote a price the wallet would charge: a type that crosses a
// service boundary is a contract, not an internal detail. See PC-01 and M-01.
//
// This file exists so the rest of the wallet keeps saying money.Positive rather
// than moneyv1.Positive at every call site. These are Go type aliases, not
// wrappers — money.Amount and moneyv1.Amount are the same type, so nothing here
// can drift from the contract.
package money

import moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

// Types.
type (
	Asset    = moneyv1.Asset
	Spec     = moneyv1.Spec
	Registry = moneyv1.Registry
	Amount   = moneyv1.Amount
	Positive = moneyv1.Positive
)

// Assets.
const (
	AssetTON    = moneyv1.AssetTON
	AssetCredit = moneyv1.AssetCredit
)

// Constructors and helpers.
var (
	NewRegistry       = moneyv1.NewRegistry
	RegistryFromSpecs = moneyv1.RegistryFromSpecs
	New               = moneyv1.New
	MustNew           = moneyv1.MustNew
	Zero              = moneyv1.Zero
	NewPositive       = moneyv1.NewPositive
	MustPositive      = moneyv1.MustPositive
	ParsePositive     = moneyv1.ParsePositive
)
