package lang

import "testing"

func TestAPlanTitledInPersianDigitsIsShownInLatinOnes(t *testing.T) {
	for in, want := range map[string]string{
		"ربات محافظ ۳۰ روزه": "30 روزه",
		"۳۰ days":            T("plan.days", V{"n": "30"}),
		"ویژه ۲":             "ویژه 2",
	} {
		if got := PlanName("ربات محافظ", in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
