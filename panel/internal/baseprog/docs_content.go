package baseprog

const articleSample = `{
      "id": "9b3c1f5e0c6a4f2e8a1d7b52c3f4e6a8d1b2c3d4e5f60718293a4b5c6d7e8f90",
      "title": "نرخ دلار در بازار آزاد امروز تغییر کرد",
      "url": "https://news.example.ir/economy/1234",
      "source": "rss-example",
      "publisher": "اخبار نمونه",
      "country": "IR",
      "language": "fa",
      "summary": "خلاصهٔ کوتاه خبر که همراه مقاله ذخیره شده است.",
      "extraction_status": "extracted",
      "image": {"id": "6571a0c2e4b0a1d2c3e4f5a6", "original_url": "https://news.example.ir/img/1234.jpg", "content_type": "image/jpeg", "width": 800, "height": 450},
      "published_at": "2026-12-11 09:15:00",
      "discovered_at": "2026-12-11T05:47:12Z"
    }`

func newsFilters() []Param {
	return []Param{
		{Name: "language", Type: "string", Example: "fa", Help: "کد زبان مقاله، مثل fa یا en."},
		{Name: "country", Type: "string", Example: "IR", Help: "کد دوحرفی کشور ناشر."},
		{Name: "publisher", Type: "string", Example: "اخبار نمونه", Help: "نام ناشر (تطبیق دقیق)."},
		{Name: "has_content", Type: "boolean", Example: "true", Help: "فقط خبرهایی که متن کامل آن‌ها استخراج شده."},
	}
}

func newsDoc() ServiceDoc {
	latest := append([]Param{limitParam("۲۰۰")}, newsFilters()...)
	search := append([]Param{
		{Name: "q", Type: "string", Example: "اقتصاد", Help: "عبارت جست‌وجو؛ روی عنوان، ناشر، خلاصه و متن استخراج‌شده."},
		{Name: "status", Type: "string", Example: "extracted", Help: "وضعیت استخراج متن مقاله."},
		{Name: "from", Type: "string", Example: "2026-12-01", Help: "از تاریخ انتشار (YYYY-MM-DD)."},
		{Name: "to", Type: "string", Example: "2026-12-11", Help: "تا تاریخ انتشار."},
		limitParam("۲۰۰"), skipParam(),
	}, newsFilters()...)
	return ServiceDoc{
		Name:  "news",
		Title: "اخبار",
		Description: "آرشیو خبرهایی که از خبرگزاری‌ها و منبع‌های خبری گردآوری می‌شود. خواندن و جست‌وجو فقط از آرشیو خود پلتفرم است " +
			"و به سایت ناشر درخواست نمی‌زند؛ بنابراین سریع است.",
		Probe: &Probe{Endpoint: "latest", Params: map[string]any{"limit": 1}, Want: "articles"},
		Endpoints: []Endpoint{
			{
				Name: "latest", Title: "آخرین خبرها",
				Summary:       "جدیدترین مقاله‌ها، با فیلتر اختیاری زبان، کشور و ناشر. بدون limit حداکثر ۱۰۰ مورد برمی‌گردد. پاسخ چند ثانیه کش می‌شود.",
				Params:        latest,
				SampleRequest: `?limit=5&language=fa`,
				SampleReply:   raw(`{"count": 1, "articles": [` + articleSample + `]}`),
			},
			{
				Name: "search", Title: "جست‌وجوی خبر",
				Summary:       "جست‌وجوی متنی در آرشیو. پاسخ همان ساختار «latest» است و متن کامل مقاله را نمی‌آورد؛ برای متن کامل از «item» استفاده کنید.",
				Params:        search,
				SampleRequest: `?q=اقتصاد&language=fa&limit=3`,
				SampleReply:   raw(`{"count": 1, "articles": [` + articleSample + `]}`),
			},
			{
				Name: "item", Title: "یک خبر با شناسه",
				Summary: "سند کامل یک مقاله با شناسهٔ «id» که از latest یا search گرفته‌اید؛ شامل متن استخراج‌شده و تصویر.",
				Params:  []Param{{Name: "id", Type: "string", Required: true, Example: "9b3c1f5e0c6a4f2e8a1d7b52c3f4e6a8d1b2c3d4e5f60718293a4b5c6d7e8f90", Help: "شناسهٔ مقاله."}},
				SampleReply: raw(`{
  "id": "9b3c1f5e0c6a4f2e8a1d7b52c3f4e6a8d1b2c3d4e5f60718293a4b5c6d7e8f90",
  "title": "نرخ دلار در بازار آزاد امروز تغییر کرد",
  "url": "https://news.example.ir/economy/1234",
  "canonical_url": "https://news.example.ir/economy/1234",
  "source": "rss-example",
  "publisher": "اخبار نمونه",
  "country": "IR",
  "language": "fa",
  "summary": "خلاصهٔ کوتاه خبر.",
  "content_text": "متن کامل استخراج‌شدهٔ مقاله ...",
  "extraction_status": "extracted",
  "published_at": "2026-12-11 09:15:00",
  "discovered_at": "2026-12-11T05:47:12Z",
  "fetched_at": "2026-12-11T05:47:20Z"
}`),
				Errors: []ErrorDoc{
					{400, "شناسه داده نشده"}, {401, "توکن نامعتبر یا ارسال‌نشده"},
					{404, "مقاله‌ای با این شناسه نیست"}, {429, "سقف درخواست پر شده"},
					{502, "سرویس پشتیبان پاسخ درستی نداد"}, {503, "سرویس پشتیبان فعلاً در دسترس نیست"},
				},
			},
		},
	}
}

const movieSample = `{
      "id": 550,
      "title": "Fight Club",
      "original_title": "Fight Club",
      "release_date": "1999-10-15",
      "language": "en-US",
      "original_language": "en",
      "region": "US",
      "popularity": 62.4,
      "vote_average": 8.4,
      "vote_count": 29500,
      "poster_path": "/pB8BM7pdSp6B6Ih7QZ4DrQ3PmJK.jpg",
      "poster_url": "https://image.tmdb.org/t/p/w500/pB8BM7pdSp6B6Ih7QZ4DrQ3PmJK.jpg",
      "backdrop_url": "https://image.tmdb.org/t/p/w1280/hZkgoQYus5vegHoetLkCJzb17zJ.jpg",
      "attribution": "This product uses the TMDB API but is not endorsed or certified by TMDB.",
      "trending": true,
      "source": "tmdb",
      "source_fetched_at": "2026-12-11T04:00:00Z"
    }`

func movieFilters() []Param {
	return []Param{
		{Name: "language", Type: "string", Example: "fa-IR", Help: "زبان عنوان‌ها و توضیح‌ها (کد TMDB، مثل fa-IR یا en-US)."},
		{Name: "region", Type: "string", Example: "US", Help: "کد دوحرفی منطقهٔ انتشار."},
		limitParam("۲۰۰"), skipParam(),
	}
}

func moviesDoc() ServiceDoc {
	list := func(name, title, summary string, extra ...Param) Endpoint {
		return Endpoint{
			Name: name, Title: title, Summary: summary,
			Params:        append(append([]Param{}, extra...), movieFilters()...),
			SampleRequest: `?region=US&limit=10`,
			SampleReply:   raw(`{"count": 1, "movies": [` + movieSample + `]}`),
		}
	}
	filters := []Param{
		{Name: "q", Type: "string", Example: "fight", Help: "بخشی از عنوان یا نام بازیگر/کارگردان."},
		{Name: "genre", Type: "string", Example: "Drama", Help: "ژانر."},
		{Name: "person", Type: "string", Example: "Brad Pitt", Help: "نام بازیگر یا عوامل."},
		{Name: "year", Type: "string", Example: "1999", Help: "سال انتشار، چهار رقم."},
	}
	return ServiceDoc{
		Name:  "movies",
		Title: "فیلم و سینما",
		Description: "فهرست فیلم‌های روز، در حال اکران و به‌زودی، با اطلاعات و تصویر. داده از TMDB گردآوری و در آرشیو خود پلتفرم نگه‌داری می‌شود؛ " +
			"با قطعی TMDB هم پاسخ می‌دهد. این محصول از TMDB استفاده می‌کند اما توسط TMDB تأیید یا گواهی نشده است.",
		Probe: &Probe{Endpoint: "trending", Params: map[string]any{"limit": 1}, Want: "movies"},
		Endpoints: []Endpoint{
			list("trending", "فیلم‌های پرطرفدار", "فیلم‌هایی که الان در جهان پرطرفدارند.", filters...),
			list("upcoming", "فیلم‌های به‌زودی", "فیلم‌هایی که به‌زودی اکران می‌شوند.", filters...),
			list("latest", "آخرین فیلم‌ها", "جدیدترین فیلم‌های آرشیو؛ فیلتر با عنوان، ژانر، بازیگر و سال.", filters...),
			list("search", "جست‌وجوی فیلم", "جست‌وجو روی عنوان، نام بازیگر و عوامل و ژانر در آرشیو (هرگز به TMDB نمی‌زند).", filters...),
			{
				Name: "item", Title: "اطلاعات کامل یک فیلم",
				Summary: "اطلاعات کامل یک فیلم با شناسهٔ TMDB؛ شامل خلاصهٔ داستان، ژانرها و عوامل.",
				Params:  []Param{{Name: "id", Type: "integer", Required: true, Example: "550", Help: "شناسهٔ فیلم در TMDB."}},
				SampleReply: raw(`{
  "id": 550,
  "title": "Fight Club",
  "original_title": "Fight Club",
  "overview": "A ticking-time-bomb insomniac and a slippery soap salesman channel primal male aggression into a shocking new form of therapy.",
  "release_date": "1999-10-15",
  "status": "Released",
  "language": "en-US",
  "original_language": "en",
  "popularity": 62.4,
  "vote_average": 8.4,
  "vote_count": 29500,
  "poster_url": "https://image.tmdb.org/t/p/w500/pB8BM7pdSp6B6Ih7QZ4DrQ3PmJK.jpg",
  "backdrop_url": "https://image.tmdb.org/t/p/w1280/hZkgoQYus5vegHoetLkCJzb17zJ.jpg",
  "attribution": "This product uses the TMDB API but is not endorsed or certified by TMDB.",
  "genres_json": "[{\"id\":18,\"name\":\"Drama\"}]",
  "credits_json": "{\"cast\":[{\"name\":\"Brad Pitt\",\"character\":\"Tyler Durden\"}]}",
  "source": "tmdb",
  "source_fetched_at": "2026-12-11T04:00:00Z",
  "updated_at": "2026-12-11T04:00:01Z"
}`),
				Errors: []ErrorDoc{
					{400, "شناسه داده نشده یا نامعتبر است"}, {401, "توکن نامعتبر یا ارسال‌نشده"},
					{404, "فیلمی با این شناسه نیست"}, {429, "سقف درخواست پر شده"},
					{502, "سرویس پشتیبان پاسخ درستی نداد"}, {503, "سرویس پشتیبان فعلاً در دسترس نیست"},
				},
			},
			{
				Name: "changes", Title: "تغییرات اخیر",
				Summary:       "تاریخچهٔ خلاصهٔ تغییرهای آرشیو فیلم (فیلم تازه یا به‌روزشده)، از جدید به قدیم.",
				Params:        []Param{limitParam("۲۰۰"), skipParam()},
				SampleRequest: `?limit=10`,
				SampleReply: raw(`{"count": 1, "changes": [{
  "id": "550:1797048001000000000", "movie_id": 550, "kind": "updated",
  "movie": ` + movieSample + `,
  "created_at": "2026-12-11T04:00:01Z"}]}`),
			},
		},
	}
}

const releaseSample = `{
      "id": "1b2c3d4e-5f60-4718-a293-a4b5c6d7e8f9",
      "title": "Fixture Album",
      "artist_names": "Fixture Artist",
      "date": "2026-11-28",
      "country": "US",
      "language": "eng",
      "label_names": "Fixture Records",
      "status": "Official",
      "cover_art_url": "https://coverartarchive.org/release/1b2c3d4e-5f60-4718-a293-a4b5c6d7e8f9/front",
      "source": "musicbrainz",
      "updated_at": "2026-12-10T20:00:00Z"
    }`

func musicDoc() ServiceDoc {
	mbid := Param{Name: "id", Type: "string", Required: true, Example: "1b2c3d4e-5f60-4718-a293-a4b5c6d7e8f9", Help: "شناسهٔ MusicBrainz (MBID، به شکل UUID)."}
	listParams := []Param{
		{Name: "q", Type: "string", Example: "love", Help: "متن آزاد روی عنوان آلبوم. نام‌های title و album هم به همین معنی پذیرفته می‌شوند."},
		{Name: "title", Type: "string", Example: "Fixture", Help: "هم‌معنی q."},
		{Name: "album", Type: "string", Example: "Fixture Album", Help: "هم‌معنی q."},
		{Name: "artist", Type: "string", Example: "Fixture Artist", Help: "نام هنرمند."},
		{Name: "label", Type: "string", Example: "Fixture Records", Help: "نام لیبل."},
		{Name: "isrc", Type: "string", Example: "USFX10000001", Help: "کد ISRC یک ترک."},
		{Name: "country", Type: "string", Example: "US", Help: "کد دوحرفی کشور انتشار."},
		{Name: "language", Type: "string", Example: "eng", Help: "زبان."},
		{Name: "from", Type: "string", Example: "2026-01", Help: "از تاریخ انتشار (YYYY، YYYY-MM یا YYYY-MM-DD)."},
		{Name: "to", Type: "string", Example: "2026-12", Help: "تا تاریخ انتشار."},
		limitParam("۲۰۰"), skipParam(),
	}
	notFound := []ErrorDoc{
		{400, "شناسه داده نشده یا MBID معتبر نیست"}, {401, "توکن نامعتبر یا ارسال‌نشده"},
		{404, "موردی با این شناسه نیست"}, {429, "سقف درخواست پر شده"},
		{502, "سرویس پشتیبان پاسخ درستی نداد"}, {503, "سرویس پشتیبان فعلاً در دسترس نیست"},
	}
	return ServiceDoc{
		Name:  "music",
		Title: "موسیقی",
		Description: "آلبوم‌ها، ترک‌ها و هنرمندان؛ اطلاعات از MusicBrainz و تصویر کاور از Cover Art Archive، در آرشیو خود پلتفرم. " +
			"فایل صوتی و متن ترانه ارائه نمی‌شود. این محصول از MusicBrainz استفاده می‌کند اما توسط آن تأیید یا گواهی نشده است.",
		Probe: &Probe{Endpoint: "latest", Params: map[string]any{"limit": 1}, Want: "releases"},
		Endpoints: []Endpoint{
			{
				Name: "latest", Title: "تازه‌ترین آلبوم‌ها",
				Summary:       "جدیدترین انتشارها؛ با فیلتر اختیاری کشور، هنرمند، لیبل و بازهٔ تاریخ.",
				Params:        listParams,
				SampleRequest: `?country=US&limit=10`,
				SampleReply:   raw(`{"count": 1, "releases": [` + releaseSample + `]}`),
			},
			{
				Name: "search", Title: "جست‌وجوی آلبوم",
				Summary:       "جست‌وجو در آرشیو با عنوان، هنرمند، لیبل، ISRC، کشور و تاریخ.",
				Params:        listParams,
				SampleRequest: `?artist=Fixture+Artist&isrc=USFX10000001`,
				SampleReply:   raw(`{"count": 1, "releases": [` + releaseSample + `]}`),
			},
			{
				Name: "release", Title: "یک آلبوم کامل",
				Summary: "آلبوم کامل با فهرست ترک‌ها.",
				Params:  []Param{mbid},
				SampleReply: raw(`{
  "release": {"id": "1b2c3d4e-5f60-4718-a293-a4b5c6d7e8f9", "title": "Fixture Album", "artist_names": "Fixture Artist", "date": "2026-11-28", "country": "US", "language": "eng", "label_names": "Fixture Records", "status": "Official", "track_ids_json": "[\"7a8b9c0d-1e2f-4a3b-8c4d-5e6f708192a3\"]", "cover_art_url": "https://coverartarchive.org/release/1b2c3d4e-5f60-4718-a293-a4b5c6d7e8f9/front", "source": "musicbrainz", "updated_at": "2026-12-10T20:00:00Z"},
  "tracks": [
    {"id": "7a8b9c0d-1e2f-4a3b-8c4d-5e6f708192a3", "title": "Fixture Song", "artist_names": "Fixture Artist", "album_title": "Fixture Album", "isrcs_json": "[\"USFX10000001\"]", "duration_ms": 215000, "source": "musicbrainz", "updated_at": "2026-12-10T20:00:00Z"}
  ]
}`),
				Errors: notFound,
			},
			{
				Name: "recording", Title: "یک ترک",
				Summary: "اطلاعات کامل یک ترک (عنوان، مدت، ISRC، هنرمندان).",
				Params:  []Param{mbid},
				SampleReply: raw(`{
  "id": "7a8b9c0d-1e2f-4a3b-8c4d-5e6f708192a3",
  "title": "Fixture Song",
  "artist_names": "Fixture Artist",
  "album_title": "Fixture Album",
  "isrcs_json": "[\"USFX10000001\"]",
  "duration_ms": 215000,
  "source": "musicbrainz",
  "updated_at": "2026-12-10T20:00:00Z"
}`),
				Errors: notFound,
			},
			{
				Name: "artist", Title: "یک هنرمند",
				Summary: "اطلاعات یک هنرمند (نام، کشور، نوع).",
				Params:  []Param{mbid},
				SampleReply: raw(`{
  "id": "2c3d4e5f-6071-4829-a3b4-c5d6e7f8091a",
  "name": "Fixture Artist",
  "sort_name": "Artist, Fixture",
  "country": "US",
  "type": "Group",
  "source": "musicbrainz",
  "updated_at": "2026-12-10T20:00:00Z"
}`),
				Errors: notFound,
			},
			{
				Name: "changes", Title: "تغییرات اخیر",
				Summary:       "تاریخچهٔ خلاصهٔ تغییرهای آرشیو موسیقی، از جدید به قدیم.",
				Params:        []Param{limitParam("۲۰۰"), skipParam()},
				SampleRequest: `?limit=10`,
				SampleReply: raw(`{"count": 1, "changes": [{
  "id": "1b2c3d4e-5f60-4718-a293-a4b5c6d7e8f9:1796932800000000000", "kind": "updated",
  "release": ` + releaseSample + `,
  "created_at": "2026-12-10T20:00:00Z"}]}`),
			},
		},
	}
}
