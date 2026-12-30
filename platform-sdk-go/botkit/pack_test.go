package botkit

import (
	"strings"
	"testing"
)

func TestPackPutsTwoShortButtonsInARow(t *testing.T) {
	kb := NewKb().Row(Btn("بالا", "x")).Pack(
		Btn("🟢 فیلم‌خانه", "a"), Btn("🔴 نگهبان گروه", "b"),
		Btn("🟢 کانال اخبار فناوری", "c"), Btn("🟢 فروشگاه بزرگ کتاب نیلوفر", "d"),
		Btn("🔄 پیگیری @my_long_name_bot", "e")).Pack(Btn("🟢 یک", "k"), Btn("🟢 دو", "f"), BtnPrimary("سه", "g"), Btn("چهار", "h")).
		Row(Btn("خانه", "i"))
	var got []string
	for _, row := range kb.Markup().InlineKeyboard {
		var r string
		for _, b := range row {
			r += b.CallbackData
		}
		got = append(got, r)
	}
	if want := "x ab c d e kf g h i"; strings.Join(got, " ") != want {
		t.Errorf("rows %q, want %q", got, want)
	}
}
