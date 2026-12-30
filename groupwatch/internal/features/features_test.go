package features

import (
	"reflect"
	"testing"
	"time"
)

func TestNormalizeFoldsPersianVariants(t *testing.T) {
	cases := []struct{ in, want string }{
		{"كتاب يك", "کتاب یک"},
		{"می‌خواهم", "میخواهم"},
		{"سَلام", "سلام"},
		{"ســلام", "سلام"},
		{"۱۲۳ ٤٥", "123 45"},
		{"HELLO", "hello"},
	}
	for _, c := range cases {
		if got := Normalize(c.in); got != c.want {
			t.Errorf("Normalize(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestTokenizeSkipsShortNumbersAndEmoji(t *testing.T) {
	toks := Tokenize(Normalize("سلام 😀😀 ۱۲۳ a کتاب! good-job 2024"))
	var words, numeric int
	for _, tk := range toks {
		if tk.Numeric {
			numeric++
		} else {
			words++
		}
		if len([]rune(tk.Text)) < 2 {
			t.Errorf("token %q is shorter than 2", tk.Text)
		}
	}
	if words != 4 || numeric != 2 { // سلام کتاب good job | 123 2024
		t.Fatalf("words=%d numeric=%d tokens=%v", words, numeric, toks)
	}
}

func TestStopwordsPersianAndEnglishAndSpellingVariants(t *testing.T) {
	for _, w := range []string{"این", "the", "AND", "یه", "می"} {
		if !IsStopword(w) {
			t.Errorf("%q should be a stop word", w)
		}
	}
	for _, w := range []string{"برنامه‌نویسی", "tensor", "کتاب"} {
		if IsStopword(w) {
			t.Errorf("%q should not be a stop word", w)
		}
	}
	// The stop-word file itself is normalised: "يك" style entries would match.
	if _, ok := stopwords()[Normalize("هيچ")]; !ok {
		t.Error("stop words must be stored normalised")
	}
}

func TestExtractCounts(t *testing.T) {
	at := time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC)
	f := Extract(Message{Sender: 7, At: at, ReplyToUser: 9,
		Text: "امروز كتاب جدید برنامه‌نویسی خریدم و خیلی خوبه 123 😀 https://t.me/x"})
	if f.Sender != 7 || f.ReplyToUser != 9 || !f.HasLink || f.MediaOnly || f.IsForward {
		t.Fatalf("flags: %+v", f)
	}
	// words: امروز کتاب جدید برنامهنویسی خریدم خیلی خوبه https t me? (me stop) ...
	if f.Words < 6 || f.Useful < 5 || f.Useful >= f.Words+1 {
		t.Fatalf("words=%d useful=%d", f.Words, f.Useful)
	}
	if f.TextHash == 0 || len(f.TokenHashes) == 0 {
		t.Fatal("hashes missing")
	}
	// Spelling variants hash the same.
	a := Extract(Message{Text: "كتاب  يك"}).TextHash
	b := Extract(Message{Text: "کتاب یک"}).TextHash
	if a != b {
		t.Fatal("normalised variants must hash equal")
	}
}

func TestExtractMediaOnlyAndSticker(t *testing.T) {
	if f := Extract(Message{Sticker: true}); !f.MediaOnly || f.TextHash != 0 {
		t.Fatalf("sticker: %+v", f)
	}
	if f := Extract(Message{Media: true, Text: "عکس"}); f.MediaOnly {
		t.Fatal("captioned media is not media-only")
	}
	if f := Extract(Message{Media: true}); !f.MediaOnly {
		t.Fatal("bare media is media-only")
	}
	if f := Extract(Message{IsForward: true, Text: "x"}); !f.IsForward {
		t.Fatal("forward lost")
	}
}

func TestDistinctTokenHashes(t *testing.T) {
	f := Extract(Message{Text: "گربه گربه گربه سگ"})
	if len(f.TokenHashes) != 2 {
		t.Fatalf("want 2 distinct hashes, got %d", len(f.TokenHashes))
	}
	if f.Useful != 4 {
		t.Fatalf("useful counts every occurrence: %d", f.Useful)
	}
}

// The privacy rule: a Feature carries no text, only numbers and hashes.
func TestFeatureHoldsNoText(t *testing.T) {
	typ := reflect.TypeOf(Feature{})
	allowed := map[reflect.Kind]bool{
		reflect.Int: true, reflect.Int64: true, reflect.Uint64: true, reflect.Bool: true,
	}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		switch {
		case f.Type.Kind() == reflect.String:
			t.Errorf("field %s is a string", f.Name)
		case f.Type == reflect.TypeOf(time.Time{}):
		case f.Type.Kind() == reflect.Slice && f.Type.Elem().Kind() == reflect.Uint64:
		case allowed[f.Type.Kind()]:
		default:
			t.Errorf("field %s has type %s, not a count or hash", f.Name, f.Type)
		}
	}
	// And nothing in the accumulator's summary is a string or byte slice either.
	st := reflect.TypeOf(Summary{})
	for i := 0; i < st.NumField(); i++ {
		if k := st.Field(i).Type.Kind(); k == reflect.String {
			t.Errorf("Summary.%s is a string", st.Field(i).Name)
		}
	}
}

func TestDayDuplicatesAcrossSeedAndShortRepeatsIgnored(t *testing.T) {
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	long := Extract(Message{Sender: 1, At: at, Text: "فروش ویژه امروز تخفیف بزرگ"})
	d := NewDay([]uint64{long.TextHash}) // seen yesterday
	d.Add(long)
	d.Add(Extract(Message{Sender: 2, At: at, Text: "سلام"}))
	d.Add(Extract(Message{Sender: 3, At: at, Text: "سلام"}))
	s := d.Summary()
	if s.Duplicates != 1 {
		t.Fatalf("duplicates=%d, want 1 (short repeats are not duplicates)", s.Duplicates)
	}
	if len(d.SeenHashes()) != 2 {
		t.Fatalf("seen hashes=%d", len(d.SeenHashes()))
	}
}

func TestDaySummaryReplyPairsAndRegularSenders(t *testing.T) {
	base := time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)
	d := NewDay(nil)
	for i := 0; i < 8; i++ { // sender 1: every 60s exactly
		d.Add(Extract(Message{Sender: 1, At: base.Add(time.Duration(i) * time.Minute), Text: "پیام شماره"}))
	}
	jit := []int{0, 40, 130, 400, 410, 900, 1500} // sender 2: irregular
	for _, s := range jit {
		d.Add(Extract(Message{Sender: 2, At: base.Add(time.Duration(s) * time.Second), ReplyToUser: 3, Text: "پیام"}))
	}
	d.Add(Extract(Message{Sender: 2, At: base, ReplyToUser: 2, Text: "خودم"})) // self reply: not a reply
	s := d.Summary()
	if s.RegularSenders != 1 {
		t.Fatalf("regular=%d", s.RegularSenders)
	}
	if s.Replies != 7 || s.ReplyPairs != 1 {
		t.Fatalf("replies=%d pairs=%d", s.Replies, s.ReplyPairs)
	}
	if s.Hours[3] != s.Messages {
		t.Fatalf("hours=%v", s.Hours)
	}
}
