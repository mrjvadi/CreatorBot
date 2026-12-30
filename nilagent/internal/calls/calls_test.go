package calls

import "testing"

func TestANameCallsOnlyAsAWordAtTheStartTheEndOrAfterAComma(t *testing.T) {
	names := []string{"نیل", "Nil"}
	for text, want := range map[string]bool{
		"نیل": true, "نیل چک کن": true, "Nil, what is this?": true, "nil": true, "اینو چک کن نیل": true,
		"سلام، نیل": true, "خب ، نیل ، این درسته؟": true, "نیل‌جان یه لحظه": true, "نيل جان": true, "نیل جون اینو ببین": true,
		"راستی. نیل بگو": true, "NIL help": true,
		"نیلوفر کجایی": false, "رود نیل": false, "سفر به رود نیل": false, "رنگ نیل": false, "نیلی": false,
		"کنار نیل قدم زدیم": false, "the score is nil": false, "nile is long": false, "آبی": false, "": false,
		"میریم رود نیل ببینیم": false,
	} {
		if got := Called(text, names); got != want {
			t.Errorf("Called(%q) = %v", text, got)
		}
	}
	for text, want := range map[string]bool{"نیل": true, "نیل جان": true, "نیل؟": true, "نیل بیا": false} {
		if Only(text, names) != want {
			t.Errorf("Only(%q) != %v", text, want)
		}
	}
}
