package settle

import "math/big"

// ViewsEarned is what n unique views of a campaign are worth in total, at the
// advertiser's price per 100 and the bot category's rate: floor(n × price ×
// rate / 10000 / 100), computed exactly (the product can pass 64 bits) and
// rounded down once, over the whole count, so a remainder is never invented
// and never lost to per-view rounding.
//
// Settlement pays the difference to what has been paid for the same (campaign,
// bot), so the running total is always this function of the running count.
func ViewsEarned(n, price100 int64, rateBps int) int64 {
	if n <= 0 || price100 <= 0 || rateBps <= 0 {
		return 0
	}
	v := new(big.Int).Mul(big.NewInt(n), big.NewInt(price100))
	v.Mul(v, big.NewInt(int64(rateBps)))
	v.Div(v, big.NewInt(10000*100))
	if !v.IsInt64() {
		return 0
	}
	return v.Int64()
}
