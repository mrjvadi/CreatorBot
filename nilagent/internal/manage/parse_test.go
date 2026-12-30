package manage

import (
	"testing"

	nilopsv1 "github.com/mrjvadi/platform-contracts/nilops/v1"
)

func TestWhatIsRead(t *testing.T) {
	for text, want := range map[string]string{
		"وضعیت سرویس‌ها":                               nilopsv1.ActionStatus,
		"نیل وضعيت ربات‌ها چطوره":                      nilopsv1.ActionStatus,
		"خطاهای آخر":                                   nilopsv1.ActionErrors,
		"امروز چند ربات ساخته شد؟":                     nilopsv1.ActionToday,
		"نیل اخرین رباتی که ساخته شده داخل پلتفرم چیه": nilopsv1.ActionLatest,
		"Today's numbers":                              nilopsv1.ActionToday,
		"کاربر ۱۲۳۴۵۶۷":                                nilopsv1.ActionUser,
		"نسخهٔ @My_Shop_Bot چنده":                      nilopsv1.ActionBot,
		"ربات @shop_bot رو ری‌استارت کن":               nilopsv1.ActionBotRestart,
		"restart @shop_bot":                            nilopsv1.ActionBotRestart,
	} {
		if a, ok := Parse(text); !ok || a.Action != want {
			t.Errorf("%q: %+v %v", text, a, ok)
		}
	}
	a, _ := Parse("کاربر ۱۲۳۴۵۶۷")
	b, _ := Parse("ریستارت @My_Shop_Bot")
	if a.Args["user"] != "1234567" || b.Args["bot"] != "my_shop_bot" {
		t.Error(a.Args, b.Args)
	}
}

func TestMenuNameAndPanel(t *testing.T) {
	if a, ok := Parse("منوی مدیریت"); !ok || !a.Menu {
		t.Error(a)
	}
	if a, ok := Parse("ربات رو ریستارت کن"); !ok || !a.NeedBot {
		t.Error(a)
	}
	for text, page := range map[string]string{
		"برداشت رو تایید کن":       "admin/withdrawals",
		"ربات @shop_bot رو حذف کن": "admin/instances",
		"توکن ربات رو عوض کن":      "admin/platform-bots",
		"قیمت پلن رو عوض کن":       "admin/catalog",
		"یک ادمین اضافه کن":        "admin/access",
	} {
		if a, ok := Parse(text); !ok || a.Page != page {
			t.Errorf("%q: %+v %v", text, a, ok)
		}
	}
}

func TestOrdinaryMessagesStayOrdinary(t *testing.T) {
	for _, text := range []string{
		"", "سلام", "قیمت دلار چنده؟", "یک ربات تلگرام چطور ساخته می‌شود؟", "@shop_bot خیلی خوبه", "وضعیت هوا",
		"ربات @a_bot و @b_bot رو ری‌استارت کن", "@shop_bot رو ری‌استارت نکن",
		"این متن طولانی است و وسط آن نوشته وضعیت سرویس‌ها و بعد هم خیلی ادامه پیدا می‌کند تا از حد بگذرد",
		"کاربر خوبی بود",
	} {
		if a, ok := Parse(text); ok {
			t.Errorf("%q: %+v", text, a)
		}
	}
}

func TestTheBotsOfOneProductAreAskedFor(t *testing.T) {
	for text, want := range map[string]string{
		"ربات های وی پی ان رو بده":               "vpn",
		"ربات وی‌پی‌ان که داخل سرویس هست رو بده": "vpn",
		"ربات vpn اخر سرویس رو بده":              "vpn",
		"لیست ربات‌های آپلودر":                   "uploader",
		"ربات وی پی ان چطور کار می‌کنه":          "",
		"یه وی پی ان خوب بده":                    "",
	} {
		a, _ := Parse(text)
		if a.Args[nilopsv1.ArgProduct] != want {
			t.Errorf("%q: %+v", text, a)
		}
	}
	if a, _ := Parse("اخرین ربات های سرویس رو بده و تمیز در بیار"); a.Action != nilopsv1.ActionLatest {
		t.Error(a)
	}
}
