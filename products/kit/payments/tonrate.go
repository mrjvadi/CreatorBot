package payments

import "math/big"

// TomanToNanoTON converts a Toman amount at tomanPerTON to integer
// nanoTON, rounded up, never float. It is the same conversion wallet's
// svc.v1.wallet.ton.quote performs; the rate itself always comes from
// that shared path (baseprog's currency service), never from the bot.
func TomanToNanoTON(toman, tomanPerTON int64) (int64, bool) {
	if toman <= 0 || tomanPerTON <= 0 {
		return 0, false
	}
	num := new(big.Int).Mul(big.NewInt(toman), big.NewInt(1_000_000_000))
	q, rem := new(big.Int).QuoRem(num, big.NewInt(tomanPerTON), new(big.Int))
	if rem.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, false
	}
	return q.Int64(), true
}
