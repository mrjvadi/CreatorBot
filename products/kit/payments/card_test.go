package payments_test

import "github.com/mrjvadi/products/kit/payments/card"

func cardParse(s string) (string, error) { return card.Parse(s) }
