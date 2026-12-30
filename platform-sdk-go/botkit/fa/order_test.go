package fa

import "testing"

func TestKeepOrder(t *testing.T) {
	for in, want := range map[string]string{
		"بودجه: 5 TON ← <b>7 TON</b>":           "بودجه: 5 TON\u200f ← <b>7 TON</b>",
		"واریز 1 TON · 3 ساعت پیش":              "واریز 1 TON\u200f · 3 ساعت پیش",
		"برداشت\n<b>1 TON</b> · 2 TON · 3 روز":  "برداشت\n<b>1 TON\u200f</b> · 2 TON\u200f · 3 روز",
		"بستهٔ Pro (3 ربات)":                    "بستهٔ Pro\u200f (3 ربات)",
		"1.2 از 5 TON":                          "1.2 از 5 TON",
		"«بستهٔ &lt;ویژه&gt;» (3 ربات)":         "«بستهٔ &lt;ویژه&gt;» (3 ربات)",
		"کد UQ1 یا 2":                           "کد UQ1 یا 2",
		"گوشی iPhone 15 و کد ep-12":             "گوشی iPhone 15 و کد ep-12",
		"پنل https://a.example:8443/x?a=1":      "پنل https://a.example:8443/x?a=1",
		"کپی کنید: <code>abc - 1</code>":        "کپی کنید: <code>abc - 1</code>",
		"Balance: 5 TON · 3 bots\nموجودی شما":   "Balance: 5 TON · 3 bots\nموجودی شما",
		"بودجه: ۵ TON ← ۷ TON، نوشتهٔ خود مالک": "بودجه: ۵ TON\u200f ← ۷ TON، نوشتهٔ خود مالک",
	} {
		if got := KeepOrder(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
		if again := KeepOrder(want); again != want {
			t.Errorf("a second pass changed %q to %q", want, again)
		}
	}
}
