package bank

import (
	"strings"
	"testing"
	"time"
)

const (
	newsFA = "وزیر اقتصاد امروز در نشست خبری اعلام کرد که دولت از ماه آینده یارانه کالاهای اساسی را برای سه دهک نخست پنجاه درصد افزایش می‌دهد و منابع آن از محل صرفه‌جویی ارزی تامین شده است"
	newsEN = "The city council voted on Tuesday to close the old central bridge for eight months starting in March while crews replace the deck and reinforce the two main piers against flooding damage"
)

func TestLookupTable(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	key := func(s string) string { return Dated(Key(s), now) }
	cases := []struct {
		name, kept, asked string
		keywords          []string
		same              bool
	}{
		{"same words", "مدارس تهران فردا تعطیل است", "مدارس تهران فردا تعطیل است", nil, true},
		{"punctuation", "مدارس تهران فردا تعطیل است؟", "مدارس تهران فردا تعطیل است", nil, true},
		{"filler", "مدارس تهران فردا تعطیل است", "آیا مدارس تهران فردا تعطیل هست", nil, true},
		{"spoken", "مدارس تهران فردا تعطیله", "مدارس تهران فردا تعطیله یا نه", nil, false},
		{"order", "مدارس تهران فردا تعطیل است", "فردا مدارس تهران تعطیل است", nil, true},
		{"please", "پایتخت استرالیا کجاست", "لطفا بگو پایتخت استرالیا کجاست", nil, true},
		{"plural", "قیمت بلیط کنسرت‌های تهران", "قیمت بلیط کنسرت تهران", nil, true},
		{"arabic letters", "پایتخت کانادا کجاست", "پايتخت كانادا کجاست", nil, true},
		{"english filler", "what is the capital of australia", "capital of australia please", nil, true},
		{"english order", "who won the world cup final", "the world cup final who won", nil, true},
		{"english article", "height of mount everest", "what is the height of mount everest", nil, true},
		{"english case", "How Does A Vaccine Work", "how does a vaccine work", nil, true},
		{"news same", newsFA, newsFA, nil, true},
		{"news channel line", newsFA, "فوری " + newsFA + " جزئیات بیشتر", []string{"یارانه", "وزیر اقتصاد"}, true},
		{"news words changed", newsFA, strings.Replace(newsFA, "اعلام کرد", "گفت", 1), []string{"یارانه"}, true},
		{"news en prefix", newsEN, "BREAKING: " + newsEN, []string{"bridge"}, true},
		{"news en reworded", newsEN, strings.Replace(newsEN, "voted on Tuesday", "decided on Tuesday", 1), []string{"bridge"}, true},
		{"news digits", newsFA, strings.Replace(newsFA, "آینده", "آیندهٔ", 1), nil, true},
		{"keywords carry it", "زمان ثبت نام کنکور سراسری", "ثبت نام کنکور سراسری", []string{"کنکور", "ثبت نام"}, true},
		{"today is that day", "مسابقه امروز ساعت چند است", "مسابقه امروز ساعت چند است", nil, true},

		{"another day", "مدارس تهران فردا تعطیل است", "مدارس تهران امروز تعطیل است", nil, false},
		{"another date", "نتیجه جلسه d1224 شورا", "نتیجه جلسه d1223 شورا", nil, false},
		{"another city", "مدارس تهران فردا تعطیل است", "مدارس مشهد فردا تعطیل است", nil, false},
		{"another city en", "what is the population of london", "what is the population of paris", nil, false},
		{"another number", "یارانه ۳۰۰ هزار تومان واریز شد", "یارانه ۴۰۰ هزار تومان واریز شد", nil, false},
		{"another year", "who won the world cup 2022", "who won the world cup 2018", nil, false},
		{"another person", "سن حسن روحانی چقدر است", "سن محمد خاتمی چقدر است", nil, false},
		{"another person en", "where was Alan Turing born", "where was Isaac Newton born", nil, false},
		{"another team", "بازی استقلال کی است", "بازی پرسپولیس کی است", nil, false},
		{"another team en", "when does liverpool play next", "when does arsenal play next", nil, false},
		{"negation", "مدارس تهران تعطیل است", "مدارس تهران تعطیل نیست", nil, false},
		{"negated verb", "دولت قانون جدید را تصویب کرد", "دولت قانون جدید را تصویب نکرد", nil, false},
		{"negation en", "is coffee bad for sleep", "is coffee not bad for sleep", nil, false},
		{"a narrower question", "هزینه ثبت نام کنکور سراسری تهران", "هزینه ثبت نام کنکور سراسری تهران برای جانبازان", nil, false},
		{"a narrower question en", "passport renewal fee london office adults", "passport renewal fee london office adults children", nil, false},
		{"another thing", "قیمت بلیط سینما", "قیمت بلیط قطار", nil, false},
		{"another question", "پایتخت استرالیا کجاست", "جمعیت استرالیا چقدر است", nil, false},
		{"news new number", newsFA, strings.Replace(newsFA, "پنجاه", "70", 1), nil, false},
		{"news other place en", newsEN + " in london", newsEN + " in paris", nil, false},
		{"news keyword swapped", newsFA, strings.Replace(newsFA, "وزیر اقتصاد", "سخنگوی مجلس", 1), []string{"وزیر اقتصاد"}, false},
		{"news development", newsFA, newsFA + " اما ساعتی بعد رئیس سازمان برنامه این خبر را تکذیب نکرد و جزئیات تازه‌ای درباره زمان اجرا، شرایط ثبت نام خانوارها و سقف پرداخت منتشر شد که با گفته قبلی تفاوت دارد", nil, false},
		{"news development en", newsEN, newsEN + " but on Friday the mayor vetoed that plan and asked engineers for a cheaper design that keeps one lane open to buses and ambulances during the whole repair period", nil, false},
		{"news negated", newsFA, strings.Replace(newsFA, "می‌دهد", "نمی‌دهد", 1), nil, false},
		{"other story", newsFA, newsEN, nil, false},
		{"older development", "قرارداد استقلال با مربی امضا شد", "مذاکره استقلال با مربی ادامه دارد", nil, false},
	}
	no := 0
	for _, c := range cases {
		if !c.same {
			no++
		}
		got, _ := Close(key(c.asked), Entry{Key: key(c.kept), Keywords: c.keywords})
		if (got == Sure) != c.same {
			t.Errorf("%s: closeness %d, want sure=%v", c.name, got, c.same)
		}
	}
	if len(cases) < 40 || no*2 < len(cases)-2 {
		t.Errorf("%d pairs, %d that must not match", len(cases), no)
	}
}

func TestValidityIsBoundByKind(t *testing.T) {
	now := time.Date(2026, 12, 25, 18, 0, 0, 0, time.UTC)
	read := Reading{Read: true}
	for _, c := range []struct {
		kind    string
		minutes int
		known   bool
		r       Reading
		asked   string
		want    time.Duration
	}{
		{KindNews, 5, true, read, "", 15 * time.Minute},
		{KindNews, 100000, true, read, "", 12 * time.Hour},
		{KindWeather, 500, true, read, "", time.Hour},
		{KindFact, 1 << 30, true, Reading{}, "", 90 * day},
		{KindFact, 0, true, Reading{}, "", 30 * day},
		{KindNews, 600, false, read, "", 10 * time.Minute},
		{KindSchedule, 0, true, read, "مدارس d1226", 30 * time.Hour},
		{KindSchedule, 100000, true, read, "مدارس d1225", 6 * time.Hour},
		{KindNews, 60, true, Reading{}, "", 0},
		{"price", 60, true, read, "", 0},
	} {
		_, got, ok := Holds(c.kind, c.minutes, c.known, c.r, c.asked, now)
		if got != c.want || ok != (c.want != 0) {
			t.Errorf("%s %d: %v %v", c.kind, c.minutes, got, ok)
		}
	}
}

func TestOnlyAQuestionThatStandsAloneIsShared(t *testing.T) {
	for q, want := range map[string]bool{
		"پایتخت استرالیا کجاست": true, "مدارس تهران فردا تعطیله؟": true, "how does a vaccine work": true,
		"قرص من رو کی بخورم": false, "اون یکی چی شد": false, "و مشهد چطور": false, "what about the other one": false,
		"خوبی؟": false, "تو کی هستی": false, "my flight time tomorrow": false, "ایمیل ali@x.com مال کیست": false,
	} {
		if got := Standalone(q); got != want {
			t.Errorf("%q: %v", q, got)
		}
	}
}
