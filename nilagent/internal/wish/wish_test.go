package wish

import (
	"testing"
	"time"
)

func TestTimesAndWishesAreReadByCode(t *testing.T) {
	now := time.Date(2026, 12, 25, 22, 13, 0, 0, time.UTC)
	for _, c := range []struct {
		message string
		after   time.Duration
		daily   bool
		items   int
		city    string
		place   string
	}{
		{"میتونی یک ساعت دیگه قیمت دلار بدی؟", time.Hour, false, 1, "", ""},
		{"نیم ساعت دیگه قیمت دلار و طلا رو بگو", 30 * time.Minute, false, 2, "", ""},
		{"۲۰ دقیقه دیگه یادم بنداز زنگ بزنم", 20 * time.Minute, false, 0, "", ""},
		{"فردا ساعت 9 قیمت دلار رو تو پیوی بگو", 10*time.Hour + 47*time.Minute, false, 1, "", Private},
		{"هر روز صبح ساعت 9 قیمت طلا رو بفرست", 10*time.Hour + 47*time.Minute, true, 1, "", ""},
		{"هر روز صبح 9 بگو هوای تهران", 10*time.Hour + 47*time.Minute, true, 0, "Tehran", ""},
		{"یادم بیار ده دقیقه دیگه اسمت رو صدا بزنم", 10 * time.Minute, false, 0, "", ""},
		{"ده دقیقه دیگه بهم بگو که اسمت رو صدا بزنم کارت دارم", 10 * time.Minute, false, 0, "", ""},
		{"ده دقیقه ای دیگه پیامم بده", 10 * time.Minute, false, 0, "", ""},
		{"چهل و پنج دقیقه دیگه یادم بنداز برم", 45 * time.Minute, false, 0, "", ""},
		{"remind me in ten minutes to call", 10 * time.Minute, false, 0, "", ""},
		{"tell me the dollar in 2 hours", 2 * time.Hour, false, 1, "", ""},
		{"remind me in half an hour to call", 30 * time.Minute, false, 0, "", ""},
		{"send me the gold price every morning at 9 here", 10*time.Hour + 47*time.Minute, true, 1, "", Here},
	} {
		w, ok := Read(c.message, now)
		if !ok || w.At.Sub(now) != c.after || w.Daily != c.daily || len(w.Items) != c.items || w.City != c.city || w.Place != c.place {
			t.Errorf("%q: %v %+v after %v", c.message, ok, w, w.At.Sub(now))
		}
	}
	if w, ok := Read("بعدا قیمت دلار رو بهم بگو", now); !ok || !w.At.IsZero() {
		t.Errorf("vague: %v %+v", ok, w)
	}
	for _, not := range []string{"قیمت دلار چنده", "بگو دلار چنده", "یک ساعت دیگه جلسه دارم", "فردا ساعت 9 مدرسه تعطیله؟", "یک ساعت دیگه یه جوک بگو", "ده دقیقه دیگه بهم بگو که خبر جدید چیه", "ده دقیقه دیگه یه جوک پیام بده",
		"ساعت 9 دلار چند بود"} {
		if w, ok := Read(not, now); ok {
			t.Errorf("%q read as a wish: %+v", not, w)
		}
	}
}

func TestWhatIsSaidBackAndWhatIsOnlyTimed(t *testing.T) {
	now := time.Date(2026, 12, 26, 20, 30, 0, 0, time.UTC)
	if w, _ := Read("ده دقیقه دیگه بهم بگو که اسمت رو صدا بزنم", now); w.Text != "اسمت رو صدا بزنم" {
		t.Errorf("text %q", w.Text)
	}
	if !Timed("یک ساعت دیگه یه جوک بگو", now) || Timed("یک ساعت دیگه جلسه دارم", now) || Timed("یه جوک بگو", now) {
		t.Error("timed")
	}
}
