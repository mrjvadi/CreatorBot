package baseprog

func jokesDoc() ServiceDoc {
	const jokeSample = `{
      "id": "0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0",
      "text": "به برنامه‌نویس گفتند: دو تا شیر بخر، اگه تخم‌مرغ داشتن شش‌تا بخر. با شش تا شیر برگشت.",
      "language": "fa",
      "category": "programming",
      "safe": true,
      "source": "local-fa-corpus",
      "license": "CC BY 4.0",
      "updated_at": "2026-12-01T08:00:00Z"
    }`
	filters := []Param{
		{Name: "language", Type: "string", Example: "fa", Help: "زبان جوک: fa یا en. اگر ندهید زبان پیش‌فرض سرویس (معمولاً فارسی) است."},
		{Name: "category", Type: "string", Example: "programming", Help: "دسته؛ فهرست در endpoint «categories»."},
	}
	return ServiceDoc{
		Name:        "jokes",
		Title:       "جوک",
		Description: "جوک‌های فارسی و انگلیسی با شناسهٔ ثابت و ذکر منبع و مجوز. فقط جوک‌های مناسب همهٔ سنین (safe) برمی‌گردد.",
		Probe:       &Probe{Endpoint: "random", Params: map[string]any{"count": 1}, Want: "jokes"},
		Endpoints: []Endpoint{
			{
				Name: "random", Title: "جوک تصادفی",
				Summary:       "یک یا چند جوک تصادفی. پاسخ چند ثانیه کش می‌شود، پس دو درخواست پشت‌سرهم ممکن است یک جوک بدهند.",
				Params:        append(append([]Param{}, filters...), Param{Name: "count", Type: "integer", Example: "3", Help: "تعداد جوک؛ حداکثر ۱۰، پیش‌فرض ۱."}),
				SampleRequest: `?language=fa&count=1`,
				SampleReply:   raw(`{"count": 1, "jokes": [` + jokeSample + `]}`),
			},
			{
				Name: "search", Title: "جست‌وجوی جوک",
				Summary:       "جست‌وجوی متنی بین جوک‌ها؛ بدون q همهٔ جوک‌های مطابق فیلترها برمی‌گردد.",
				Params:        append([]Param{{Name: "q", Type: "string", Example: "برنامه‌نویس", Help: "عبارت جست‌وجو."}}, append(append([]Param{}, filters...), limitParam("۲۰۰"), skipParam())...),
				SampleRequest: `?q=برنامه‌نویس&language=fa`,
				SampleReply:   raw(`{"count": 1, "jokes": [` + jokeSample + `]}`),
			},
			{
				Name: "item", Title: "یک جوک با شناسه",
				Summary:     "یک جوک با شناسهٔ «id».",
				Params:      []Param{{Name: "id", Type: "string", Required: true, Example: "0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0", Help: "شناسهٔ جوک."}},
				SampleReply: raw(jokeSample),
				Errors: []ErrorDoc{
					{400, "شناسه داده نشده"}, {401, "توکن نامعتبر یا ارسال‌نشده"},
					{404, "جوکی با این شناسه نیست"}, {429, "سقف درخواست پر شده"},
					{502, "سرویس پشتیبان پاسخ درستی نداد"}, {503, "سرویس پشتیبان فعلاً در دسترس نیست"},
				},
			},
			{
				Name: "categories", Title: "دسته‌های جوک",
				Summary:     "فهرست دسته‌هایی که می‌شود در random و search به کار برد.",
				SampleReply: raw(`{"count": 3, "categories": ["programming", "pun", "general"]}`),
			},
		},
	}
}

func fortuneDoc() ServiceDoc {
	const fortuneSample = `{
  "id": "ganjoor-1",
  "poem_id": 1,
  "order": 1,
  "title": "غزل شمارهٔ ۱",
  "verses": [
    "الا یا ایها الساقی ادر کأسا و ناولها",
    "که عشق آسان نمود اول ولی افتاد مشکل‌ها",
    "به بوی نافه‌ای کاخر صبا زان طره بگشاید",
    "ز تاب جعد مشکینش چه خون افتاد در دل‌ها"
  ],
  "source": "ganjoor",
  "source_url": "https://ganjoor.net/hafez/ghazal/sh1",
  "license": "public domain",
  "disclaimer": "این فال حافظ صرفاً جنبهٔ فرهنگی و سرگرمی دارد؛ متن اصیل غزل حافظ شیرازی است و نباید به‌عنوان توصیهٔ پزشکی، مالی، حقوقی یا هر تصمیم سرنوشت‌ساز دیگر در نظر گرفته شود.",
  "method": "random",
  "selected_at": "2026-12-11T10:30:00Z"
}`
	return ServiceDoc{
		Name:  "fortune",
		Title: "فال حافظ",
		Description: "فال حافظ از دیوان کامل حافظ شیرازی (متن گنجور، مالکیت عمومی). کاملاً فرهنگی و سرگرمی است و در هر پاسخ این تذکر در فیلد «disclaimer» می‌آید؛ " +
			"تعبیر و تفسیر ارائه نمی‌شود.",
		Probe: &Probe{Endpoint: "hafez", Want: "verses"},
		Endpoints: []Endpoint{
			{
				Name: "hafez", Title: "فال تصادفی",
				Summary:     "یک غزل کاملاً تصادفی.",
				SampleReply: raw(fortuneSample),
				Errors: []ErrorDoc{
					{401, "توکن نامعتبر یا ارسال‌نشده"}, {404, "دیوان هنوز بارگذاری نشده است"},
					{429, "سقف درخواست پر شده"}, {502, "سرویس پشتیبان پاسخ درستی نداد"}, {503, "سرویس پشتیبان فعلاً در دسترس نیست"},
				},
			},
			{
				Name: "daily", Title: "فال روزانه",
				Summary:       "برای هر «seed» و هر روز (به وقت تهران) همیشه همان غزل را می‌دهد؛ برای فال روزانهٔ هر کاربر seed را شناسهٔ او بگذارید. بدون seed فال روزانهٔ مشترک است.",
				Params:        []Param{{Name: "seed", Type: "string", Example: "user-1234", Help: "هر رشتهٔ دلخواه تا ۱۲۸ نویسه، مثلاً شناسهٔ کاربر."}},
				SampleRequest: `?seed=user-1234`,
				SampleReply: raw(`{
  "id": "ganjoor-1", "poem_id": 1, "order": 1, "title": "غزل شمارهٔ ۱",
  "verses": ["الا یا ایها الساقی ادر کأسا و ناولها", "که عشق آسان نمود اول ولی افتاد مشکل‌ها"],
  "source": "ganjoor", "source_url": "https://ganjoor.net/hafez/ghazal/sh1", "license": "public domain",
  "disclaimer": "این فال حافظ صرفاً جنبهٔ فرهنگی و سرگرمی دارد ...",
  "method": "daily", "date": "2026-12-11", "selected_at": "2026-12-11T10:30:00Z"
}`),
				Errors: []ErrorDoc{
					{400, "seed بیش از ۱۲۸ نویسه است"}, {401, "توکن نامعتبر یا ارسال‌نشده"},
					{404, "دیوان هنوز بارگذاری نشده است"}, {429, "سقف درخواست پر شده"},
					{502, "سرویس پشتیبان پاسخ درستی نداد"}, {503, "سرویس پشتیبان فعلاً در دسترس نیست"},
				},
			},
			{
				Name: "item", Title: "یک غزل با شناسه",
				Summary: "غزل مشخص با شناسه (مثل ganjoor-1)؛ بدون فیلدهای method و date.",
				Params:  []Param{{Name: "id", Type: "string", Required: true, Example: "ganjoor-1", Help: "شناسهٔ غزل."}},
				SampleReply: raw(`{
  "id": "ganjoor-1", "poem_id": 1, "order": 1, "title": "غزل شمارهٔ ۱",
  "verses": ["الا یا ایها الساقی ادر کأسا و ناولها", "که عشق آسان نمود اول ولی افتاد مشکل‌ها"],
  "source": "ganjoor", "source_url": "https://ganjoor.net/hafez/ghazal/sh1", "license": "public domain",
  "disclaimer": "این فال حافظ صرفاً جنبهٔ فرهنگی و سرگرمی دارد ..."
}`),
				Errors: []ErrorDoc{
					{400, "شناسه داده نشده"}, {401, "توکن نامعتبر یا ارسال‌نشده"},
					{404, "غزلی با این شناسه نیست"}, {429, "سقف درخواست پر شده"},
					{502, "سرویس پشتیبان پاسخ درستی نداد"}, {503, "سرویس پشتیبان فعلاً در دسترس نیست"},
				},
			},
			{
				Name: "about", Title: "دربارهٔ این سرویس",
				Summary: "منبع، مجوز، تعداد غزل‌ها و روش‌های انتخاب.",
				SampleReply: raw(`{
  "service": "fortune",
  "description": "فال حافظ — یک قابلیت فرهنگی و سرگرمی مبتنی بر غزلیات اصیل حافظ شیرازی، نه پیش‌بینی یا توصیهٔ قطعی.",
  "disclaimer": "این فال حافظ صرفاً جنبهٔ فرهنگی و سرگرمی دارد ...",
  "source": "ganjoor",
  "source_url": "https://ganjoor.net/hafez/ghazal",
  "license": "public domain — کلاسیک فارسی، سرودهٔ حافظ شیرازی (قرن هشتم هجری)",
  "ghazal_count": 495,
  "selection_methods": ["random", "daily"],
  "interpretation_note": "در حال حاضر هیچ تعبیر یا تفسیری ارائه نمی‌شود ..."
}`),
			},
		},
	}
}

func weatherDoc() ServiceDoc {
	loc := []Param{
		{Name: "lat", Type: "number", Example: "35.6892", Help: "عرض جغرافیایی (۹۰- تا ۹۰). باید همراه lon بیاید."},
		{Name: "lon", Type: "number", Example: "51.3890", Help: "طول جغرافیایی (۱۸۰- تا ۱۸۰)."},
		{Name: "location_id", Type: "integer", Example: "112931", Help: "به‌جای lat و lon: شناسهٔ مکان از endpoint «geocode». فقط یکی از این دو روش."},
	}
	units := []Param{
		{Name: "temperature_unit", Type: "string", Example: "celsius", Enum: []string{"celsius", "fahrenheit"}, Help: "واحد دما؛ پیش‌فرض celsius."},
		{Name: "wind_speed_unit", Type: "string", Example: "kmh", Enum: []string{"kmh", "mph", "ms", "kn"}, Help: "واحد سرعت باد؛ پیش‌فرض kmh."},
		{Name: "precipitation_unit", Type: "string", Example: "mm", Enum: []string{"mm", "inch"}, Help: "واحد بارش؛ پیش‌فرض mm."},
		{Name: "timezone", Type: "string", Example: "Asia/Tehran", Help: "منطقهٔ زمانی IANA یا auto؛ پیش‌فرض auto."},
	}
	cat := func(parts ...[]Param) []Param {
		var out []Param
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	badLoc := []ErrorDoc{
		{400, "مختصات یا شناسهٔ مکان داده نشده، خارج از بازه، یا واحد/فیلد نامعتبر"},
		{401, "توکن نامعتبر یا ارسال‌نشده"}, {404, "مکانی با این شناسه پیدا نشد"},
		{429, "سقف درخواست پر شده"}, {502, "منبع داده (Open-Meteo) پاسخ درستی نداد"}, {503, "سرویس فعلاً در دسترس نیست"},
	}
	const unitsSample = `{"temperature": "celsius", "wind_speed": "kmh", "precipitation": "mm", "timezone": "Asia/Tehran"}`
	const disc = `"disclaimer": "Forecast data from Open-Meteo (open-meteo.com); not a certified source and not suitable for emergency, aviation, or marine safety decisions."`
	return ServiceDoc{
		Name:  "weather",
		Title: "آب‌وهوا",
		Description: "وضعیت فعلی و پیش‌بینی آب‌وهوا برای هر نقطه از جهان، با داده Open-Meteo. این داده خروجی مدل پیش‌بینی است، نه رصد رسمی؛ " +
			"برای تصمیم‌های اضطراری، هوانوردی یا دریانوردی مناسب نیست. فیلد «weather_text» انگلیسی است و «weather_code» همان کد WMO است.",
		Probe: &Probe{Endpoint: "current", Params: map[string]any{"lat": 35.6892, "lon": 51.389}, Want: "current"},
		Endpoints: []Endpoint{
			{
				Name: "geocode", Title: "پیدا کردن مکان با نام",
				Summary: "نام یک شهر را به مختصات و شناسه تبدیل می‌کند. نتیجه را در current و forecast با location_id یا lat/lon به کار ببرید. پاسخ ۲۴ ساعت کش می‌شود.",
				Params: []Param{
					{Name: "name", Type: "string", Required: true, Example: "Tehran", Help: "نام شهر یا مکان."},
					{Name: "count", Type: "integer", Example: "5", Help: "تعداد نتیجه؛ حداکثر ۵۰."},
					{Name: "language", Type: "string", Example: "en", Help: "زبان نام‌ها؛ کد دوحرفی (پیش‌فرض en)."},
				},
				SampleRequest: `?name=Tehran&count=1`,
				SampleReply: raw(`{
  "count": 1,
  "locations": [
    {"id": 112931, "name": "Tehran", "latitude": 35.69439, "longitude": 51.42151, "elevation": 1180, "country_code": "IR", "country": "Iran", "admin1": "Tehran", "timezone": "Asia/Tehran", "population": 7153309}
  ]
}`),
				Errors: []ErrorDoc{
					{400, "name داده نشده یا language نامعتبر است"}, {401, "توکن نامعتبر یا ارسال‌نشده"},
					{429, "سقف درخواست پر شده"}, {502, "منبع داده پاسخ درستی نداد"}, {503, "سرویس فعلاً در دسترس نیست"},
				},
			},
			{
				Name: "current", Title: "وضعیت فعلی",
				Summary:       "دما، رطوبت، باد و وضعیت آسمان در همین لحظه. مکان را با lat+lon یا location_id بدهید. پاسخ ۵ دقیقه کش می‌شود.",
				Params:        cat(loc, units),
				SampleRequest: `?lat=35.6892&lon=51.3890`,
				SampleReply: raw(`{
  "latitude": 35.6892, "longitude": 51.389,
  "timezone": "Asia/Tehran", "utc_offset_seconds": 12600,
  "units": ` + unitsSample + `,
  "current": {
    "time": "2026-12-11T14:00:00Z", "temperature": 11.4, "apparent_temperature": 9.8, "humidity_percent": 42,
    "is_day": true, "precipitation": 0, "weather_code": 1, "weather_text": "mainly clear",
    "wind_speed": 8.3, "wind_direction": 285
  },
  ` + disc + `
}`),
				Errors: badLoc,
			},
			{
				Name: "forecast", Title: "پیش‌بینی",
				Summary: "پیش‌بینی ساعتی و روزانه. با days تعداد روز (تا ۱۶) و با hourly و daily فیلدهای دلخواه را انتخاب کنید؛ فقط فیلدهای انتخاب‌شده پر می‌شوند. پاسخ ۱۵ دقیقه کش می‌شود.",
				Params: cat(loc, units, []Param{
					{Name: "days", Type: "integer", Example: "5", Help: "تعداد روز پیش‌بینی؛ ۱ تا ۱۶، پیش‌فرض ۷."},
					{Name: "hourly", Type: "string", Example: "temperature_2m,precipitation_probability,weather_code", Help: "فیلدهای ساعتی، جداشده با ویرگول. مجاز: temperature_2m، precipitation_probability، precipitation، weather_code، relative_humidity_2m، wind_speed_10m. پیش‌فرض: temperature_2m,precipitation_probability,weather_code."},
					{Name: "daily", Type: "string", Example: "weather_code,temperature_2m_max,temperature_2m_min", Help: "فیلدهای روزانه. مجاز: weather_code، temperature_2m_max، temperature_2m_min، sunrise، sunset، precipitation_sum. پیش‌فرض: weather_code,temperature_2m_max,temperature_2m_min,sunrise,sunset."},
				}),
				SampleRequest: `?lat=35.6892&lon=51.3890&days=2&hourly=temperature_2m&daily=weather_code,temperature_2m_max,temperature_2m_min`,
				SampleReply: raw(`{
  "latitude": 35.6892, "longitude": 51.389,
  "timezone": "Asia/Tehran", "utc_offset_seconds": 12600,
  "units": ` + unitsSample + `,
  "days": 2,
  "hourly": {"time": ["2026-12-11T00:00:00Z", "2026-12-11T01:00:00Z"], "temperature": [7.1, 6.8]},
  "daily": {"time": ["2026-12-11", "2026-12-12"], "weather_code": [1, 3], "weather_text": ["mainly clear", "overcast"], "temperature_max": [13.2, 11.0], "temperature_min": [4.1, 3.5]},
  ` + disc + `
}`),
				Errors: badLoc,
			},
			{
				Name: "air-quality", Title: "کیفیت هوا",
				Summary: "شاخص‌های لحظه‌ای کیفیت هوا. این قابلیت ممکن است روی سرور فعال نباشد؛ آن‌وقت ۵۰۳ می‌گیرید.",
				Params: cat(loc, []Param{
					{Name: "timezone", Type: "string", Example: "auto", Help: "منطقهٔ زمانی IANA یا auto."},
					{Name: "fields", Type: "string", Example: "us_aqi,pm2_5,pm10,ozone", Help: "فیلدها، جداشده با ویرگول. مجاز: us_aqi، european_aqi، pm2_5، pm10، ozone، carbon_monoxide، nitrogen_dioxide، sulphur_dioxide."},
				}),
				SampleRequest: `?lat=35.6892&lon=51.3890`,
				SampleReply: raw(`{
  "latitude": 35.6892, "longitude": 51.389, "timezone": "Asia/Tehran", "utc_offset_seconds": 12600,
  "air_quality": {"time": "2026-12-11T14:00:00Z", "us_aqi": 112, "pm2_5": 41.2, "pm10": 66.0, "ozone": 38.5},
  ` + disc + `
}`),
				Errors: badLoc,
			},
		},
	}
}

func dictionaryDoc() ServiceDoc {
	const entry = `{
      "id": "mediawiki:en:cat:noun",
      "word": "cat",
      "language": "en",
      "part_of_speech": "noun",
      "definitions": ["A mammal of the family Felidae."],
      "examples": ["civet cat"],
      "pronunciations": [{"text": "/kæt/", "audio": "https://upload.wikimedia.org/example/en-us-cat.ogg"}],
      "related": ["feline"],
      "source": "mediawiki",
      "source_url": "https://en.wiktionary.org/wiki/cat",
      "license": "CC BY-SA 4.0",
      "attribution": "Wiktionary contributors, https://en.wiktionary.org/wiki/cat (CC BY-SA 4.0)",
      "updated_at": "2026-12-08T12:00:00Z"
    }`
	lookup := []Param{
		{Name: "word", Type: "string", Required: true, Example: "cat", Help: "واژه؛ حداکثر ۶۴ نویسه."},
		{Name: "language", Type: "string", Required: true, Example: "en", Help: "زبان واژه؛ فهرست مجاز در endpoint «languages»."},
		{Name: "provider", Type: "string", Example: "mediawiki", Enum: []string{"mediawiki", "dictionaryapi"}, Help: "منبع؛ بدون آن به ترتیب همهٔ منبع‌های فعال امتحان می‌شوند."},
	}
	errs := []ErrorDoc{
		{400, "word یا language نیامده/نامعتبر است، یا provider ناشناخته است"}, {401, "توکن نامعتبر یا ارسال‌نشده"},
		{404, "برای این واژه و زبان معنایی پیدا نشد"}, {429, "سقف درخواست پر شده"},
		{502, "منبع داده پاسخ درستی نداد"}, {503, "سرویس فعلاً در دسترس نیست"},
	}
	return ServiceDoc{
		Name:  "dictionary",
		Title: "دیکشنری",
		Description: "معنی، مثال، تلفظ و واژه‌های مرتبط، به زبان خود واژه (نه ترجمه). منبع اصلی ویکی‌واژه (CC BY-SA) است و در هر ردیف منبع و مجوز می‌آید. " +
			"اگر برای زبان درخواستی چیزی نباشد «پیدا نشد» می‌گیرید، نه معنی زبانی دیگر.",
		Probe: &Probe{Endpoint: "lookup", Params: map[string]any{"word": "cat", "language": "en"}, Want: "entries"},
		Endpoints: []Endpoint{
			{
				Name: "lookup", Title: "معنی یک واژه",
				Summary:       "همهٔ معناهای واژه، هر معنی یک ردیف (به تفکیک نقش دستوری).",
				Params:        lookup,
				SampleRequest: `?word=cat&language=en`,
				SampleReply:   raw(`{"word": "cat", "language": "en", "count": 1, "entries": [` + entry + `]}`),
				Errors:        errs,
			},
			{
				Name: "related", Title: "واژه‌های مرتبط",
				Summary:       "مترادف و متضاد و هر واژهٔ مرتبطی که منبع داده، از همهٔ معناهای واژه، بدون تکرار. واژه‌ای که هست ولی مرتبطی ندارد فهرست خالی می‌دهد، نه خطا.",
				Params:        lookup,
				SampleRequest: `?word=cat&language=en`,
				SampleReply:   raw(`{"word": "cat", "language": "en", "related": ["feline", "kitty"]}`),
				Errors:        errs,
			},
			{
				Name: "search", Title: "جست‌وجوی واژه",
				Summary: "جست‌وجوی عنوان واژه‌ها (نه تعریف کامل) در ویکی‌واژه.",
				Params: []Param{
					{Name: "q", Type: "string", Required: true, Example: "cat", Help: "عبارت جست‌وجو."},
					{Name: "limit", Type: "integer", Example: "10", Help: "تعداد نتیجه؛ حداکثر ۵۰."},
					skipParam(),
				},
				SampleRequest: `?q=cat&limit=3`,
				SampleReply:   raw(`{"query": "cat", "count": 3, "limit": 3, "skip": 0, "words": ["cat", "catalog", "category"]}`),
				Errors: []ErrorDoc{
					{400, "q نیامده یا limit/skip منفی است"}, {401, "توکن نامعتبر یا ارسال‌نشده"},
					{429, "سقف درخواست پر شده"}, {502, "منبع داده پاسخ درستی نداد"}, {503, "سرویس فعلاً در دسترس نیست"},
				},
			},
			{
				Name: "languages", Title: "زبان‌های پشتیبانی‌شده",
				Summary:     "همان زبان‌هایی که lookup و related می‌پذیرند.",
				SampleReply: raw(`{"count": 3, "languages": [{"code": "en", "name": "English"}, {"code": "fa", "name": "Persian"}, {"code": "ar", "name": "Arabic"}]}`),
			},
		},
	}
}

func translationDoc() ServiceDoc {
	return ServiceDoc{
		Name:  "translation",
		Title: "ترجمهٔ متن",
		Description: "ترجمه و تشخیص زبان متن. متن شما در هیچ لاگی نوشته نمی‌شود و به‌صورت پیش‌فرض کش هم نمی‌شود. " +
			"اگر هیچ مترجمی در سرور فعال نباشد این سرویس خطا می‌دهد.",
		Probe: &Probe{Endpoint: "translate", Params: map[string]any{"text": "Hello", "source": "en", "target": "fa"}, Want: "translated_text"},
		Endpoints: []Endpoint{
			{
				Name: "translate", Title: "ترجمه",
				Summary: "ترجمهٔ یک متن (text) یا چند متن با هم (texts، فقط در بدنهٔ JSON). دقیقاً یکی از این دو را بدهید. مقصد (target) الزامی است؛ مبدأ (source) خالی یا auto یعنی تشخیص خودکار.",
				Params: []Param{
					{Name: "text", Type: "string", Example: "Hello", Help: "یک متن برای ترجمه. با texts هم‌زمان نیاید."},
					{Name: "texts", Type: "array", Example: `["Hello","Goodbye"]`, Help: "چند متن برای ترجمهٔ دسته‌ای؛ فقط در بدنهٔ JSON با POST."},
					{Name: "source", Type: "string", Example: "en", Help: "زبان مبدأ (BCP-47) یا auto."},
					{Name: "target", Type: "string", Required: true, Example: "fa", Help: "زبان مقصد (BCP-47)."},
				},
				SampleRequest: `{"text": "Hello", "source": "en", "target": "fa"}`,
				SampleReply: raw(`{
  "translated_text": "سلام",
  "source_language": "en",
  "target_language": "fa",
  "provider": "libretranslate",
  "request_id": "a1b2c3d4e5f60718"
}`),
				Errors: []ErrorDoc{
					{400, "متن خالی/ناجور، هم text و هم texts، تعداد یا حجم بیش از حد، یا target نامعتبر"},
					{401, "توکن نامعتبر یا ارسال‌نشده"}, {429, "سقف درخواست پر شده"},
					{502, "مترجم پاسخ درستی نداد"}, {503, "مترجمی فعال نیست یا در دسترس نیست"},
				},
			},
			{
				Name: "detect", Title: "تشخیص زبان",
				Summary:       "زبان یک متن را حدس می‌زند.",
				Params:        []Param{{Name: "text", Type: "string", Required: true, Example: "Bonjour tout le monde", Help: "متن."}},
				SampleRequest: `?text=Bonjour+tout+le+monde`,
				SampleReply:   raw(`{"language": "fr", "confidence": 0.97, "provider": "libretranslate", "request_id": "a1b2c3d4e5f60718"}`),
				Errors: []ErrorDoc{
					{400, "متن خالی یا نامعتبر است"}, {401, "توکن نامعتبر یا ارسال‌نشده"},
					{429, "سقف درخواست پر شده"}, {502, "مترجم پاسخ درستی نداد"}, {503, "مترجمی فعال نیست"},
				},
			},
			{
				Name: "languages", Title: "زبان‌های پشتیبانی‌شده",
				Summary:     "فهرست زبان‌هایی که مترجم فعلی می‌شناسد.",
				SampleReply: raw(`{"provider": "libretranslate", "languages": [{"code": "en", "name": "English"}, {"code": "fa", "name": "Persian"}, {"code": "de", "name": "German"}]}`),
			},
		},
	}
}

func chartDoc() ServiceDoc {
	return ServiceDoc{
		Name:  "chart",
		Title: "تصویر نمودار قیمت",
		Description: "یک تصویر PNG از نمودار قیمت یک نماد، روی CDN پلتفرم. فقط نماد را می‌دهید و یک لینک می‌گیرید که می‌توانید در تلگرام به‌صورت عکس بفرستید. " +
			"نمودار تا یک دقیقه کش می‌شود و لینک قدیمی چند دقیقه بعد از جایگزینی هنوز کار می‌کند.",
		Endpoints: []Endpoint{
			{
				Name: "get", Title: "نمودار یک نماد",
				Summary:       "لینک تصویر نمودار قیمت نماد، همراه با قیمتی که روی تصویر کشیده شده. cached=false یعنی همین حالا ساخته شد.",
				Params:        []Param{{Name: "symbol", Type: "string", Required: true, Example: "usd", Help: "نماد قیمت؛ همان نمادهای سرویس currency. حروف بزرگ و کوچک فرقی ندارد."}},
				SampleRequest: `?symbol=usd`,
				SampleReply: raw(`{
  "symbol": "usd",
  "url": "https://cdn.example.org/f/6571a0c2e4b0a1d2/usd-1797000000.png",
  "file_id": "6571a0c2e4b0a1d2",
  "width": 800,
  "height": 450,
  "price": 177250,
  "currency": "IRT",
  "rendered_at": "2026-12-11T14:20:00Z",
  "cached": true
}`),
				Errors: []ErrorDoc{
					{400, "symbol داده نشده"}, {401, "توکن نامعتبر یا ارسال‌نشده"},
					{404, "برای این نماد قیمتی نیست"}, {429, "سقف درخواست پر شده"},
					{502, "سرویس پشتیبان پاسخ درستی نداد"}, {503, "سرویس پشتیبان فعلاً در دسترس نیست"},
				},
			},
		},
	}
}
