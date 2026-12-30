package baseprog

import "encoding/json"

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func limitParam(max string) Param {
	return Param{Name: "limit", Type: "integer", Example: "10", Help: "حداکثر تعداد نتیجه (سقف " + max + ")."}
}

func skipParam() Param {
	return Param{Name: "skip", Type: "integer", Example: "0", Help: "تعداد نتیجه‌ای که از ابتدا رد می‌شود (برای صفحه‌بندی)."}
}

func buildCatalogue() []ServiceDoc {
	return []ServiceDoc{
		currencyDoc(), newsDoc(), weatherDoc(), fortuneDoc(), jokesDoc(),
		moviesDoc(), musicDoc(), dictionaryDoc(), translationDoc(), chartDoc(),
	}
}

func currencyDoc() ServiceDoc {
	return ServiceDoc{
		Name:  "currency",
		Title: "قیمت ارز، طلا و رمزارز",
		Description: "قیمت زندهٔ دلار، یورو، طلا، سکه و ارزهای دیجیتال به هر واحد پولی که بخواهید (تومان، ریال، دلار و ...). " +
			"هر قیمت از ترکیب چند منبع محاسبه می‌شود و منبع آن نمایش داده نمی‌شود. " +
			"فهرست نمادها را با «symbols» بگیرید و قیمت یک نماد را با «symbol».",
		Probe: &Probe{Endpoint: "symbol", Params: map[string]any{"symbol": "usd"}, Want: "price"},
		Endpoints: []Endpoint{
			{
				Name:    "symbols",
				Title:   "فهرست نمادها",
				Summary: "همهٔ نمادهای قابل‌پرسش (مثل bitcoin، usd، gold18) با نام فارسی. مقدار «symbol» هر ردیف را در «symbol» و «history» به کار ببرید.",
				Params:  nil,
				SampleReply: raw(`{
  "count": 2,
  "symbols": [
    {"symbol": "bitcoin", "label": "بیت‌کوین", "labels": ["Bitcoin", "بیت‌کوین"], "source_count": 3},
    {"symbol": "usd", "label": "دلار", "source_count": 1}
  ]
}`),
			},
			{
				Name:    "symbol",
				Title:   "قیمت یک نماد",
				Summary: "قیمت ترکیبی و تمیز یک نماد. اگر «currency» ندهید به واحد پیش‌فرض خود نماد (معمولاً تومان) برمی‌گردد. قیمت «price» میانگین منابع و «median» میانهٔ آن‌هاست و واحد هر دو همان «currency» پاسخ است. وقتی «sample_size» سه یا بیشتر است از «median» استفاده کنید: یک منبع خراب یا پرت، میانه را جابه‌جا نمی‌کند ولی میانگین را بله. کلیدهای {{currency.*}} هم همین قاعده را دارند.",
				Params: []Param{
					{Name: "symbol", Type: "string", Required: true, Example: "bitcoin", Help: "نماد؛ حروف بزرگ و کوچک فرقی ندارد. فهرست کامل: endpoint «symbols»."},
					{Name: "currency", Type: "string", Example: "USD", Help: "واحدی که قیمت به آن تبدیل شود، مثل USD، EUR، IRT (تومان) یا IRR (ریال)."},
					{Name: "country", Type: "string", Example: "TR", Help: "به‌جای currency: کد دوحرفی کشور (ISO)؛ به پول همان کشور تبدیل می‌شود. اگر currency هم بدهید currency برنده است."},
					{Name: "lang", Type: "string", Example: "fa", Help: "زبان «label» در پاسخ؛ پیش‌فرض فارسی."},
				},
				SampleRequest: `?symbol=bitcoin&currency=USD`,
				SampleReply: raw(`{
  "symbol": "bitcoin",
  "label": "بیت‌کوین",
  "price": 51351.57,
  "median": 47182.18,
  "currency": "USD",
  "sample_size": 6,
  "updated_at": "2026-11-03 12:53:39",
  "min": 46525.6,
  "max": 72750.37,
  "deviation": 9586.24
}`),
				Errors: []ErrorDoc{
					{400, "نماد داده نشده یا واحد/کشور شناخته‌شده نیست"},
					{401, "توکن نامعتبر یا ارسال‌نشده"},
					{404, "این نماد وجود ندارد یا هنوز داده‌ای برایش نرسیده"},
					{429, "سقف درخواست پر شده"},
					{502, "سرویس پشتیبان پاسخ درستی نداد"},
					{503, "سرویس پشتیبان فعلاً در دسترس نیست"},
				},
			},
			{
				Name:    "history",
				Title:   "نمودار تاریخی (کندل)",
				Summary: "قیمت یک نماد در بازهٔ گذشته، تقسیم‌شده به کندل‌های OHLC هم‌اندازه. اگر هیچ پارامتر زمانی ندهید هفت روز اخیر در ۲۴ کندل برمی‌گردد.",
				Params: []Param{
					{Name: "symbol", Type: "string", Required: true, Example: "usd", Help: "نماد (فهرست در endpoint «symbols»)."},
					{Name: "days", Type: "integer", Example: "7", Help: "تعداد روزهای گذشته؛ حداکثر ۳۶۵."},
					{Name: "hours", Type: "integer", Example: "24", Help: "تعداد ساعت‌های گذشته؛ اگر با days بیاید hours برنده است."},
					{Name: "candles", Type: "integer", Example: "24", Help: "تعداد کندل‌هایی که بازه به آن تقسیم می‌شود؛ حداکثر ۵۰۰، پیش‌فرض ۲۴."},
				},
				SampleRequest: `?symbol=usd&days=1&candles=3`,
				SampleReply: raw(`{
  "symbol": "USD",
  "from": "2026-12-10T14:20:05Z",
  "candles": 3,
  "count": 3,
  "history": [
    {"time": "2026-12-10T14:20:05Z", "open": 176200, "high": 176900, "low": 176000, "close": 176700},
    {"time": "2026-12-10T22:20:05Z", "open": 176700, "high": 177100, "low": 176500, "close": 176950},
    {"time": "2026-12-11T06:20:05Z", "open": 176950, "high": 177400, "low": 176800, "close": 177250}
  ]
}`),
				Errors: []ErrorDoc{
					{400, "نماد داده نشده یا days/hours/candles منفی یا بیشتر از سقف است"},
					{401, "توکن نامعتبر یا ارسال‌نشده"},
					{404, "این نماد وجود ندارد"},
					{429, "سقف درخواست پر شده"},
					{502, "سرویس پشتیبان پاسخ درستی نداد"},
					{503, "سرویس پشتیبان فعلاً در دسترس نیست"},
				},
			},
		},
	}
}
