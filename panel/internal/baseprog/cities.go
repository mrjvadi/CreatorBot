package baseprog

// City is one Iranian city a weather key can name.
type City struct {
	Slug  string  `json:"slug"`
	Title string  `json:"title"`
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
}

// Cities is the fixed list behind the {{weather.<slug>}} keys.
var Cities = []City{
	{"tehran", "تهران", 35.6892, 51.3890},
	{"mashhad", "مشهد", 36.2605, 59.6168},
	{"isfahan", "اصفهان", 32.6546, 51.6680},
	{"shiraz", "شیراز", 29.5918, 52.5837},
	{"tabriz", "تبریز", 38.0962, 46.2738},
	{"karaj", "کرج", 35.8400, 50.9391},
	{"qom", "قم", 34.6416, 50.8746},
	{"ahvaz", "اهواز", 31.3183, 48.6706},
	{"kermanshah", "کرمانشاه", 34.3277, 47.0778},
	{"urmia", "ارومیه", 37.5527, 45.0761},
	{"rasht", "رشت", 37.2808, 49.5832},
	{"zahedan", "زاهدان", 29.4963, 60.8629},
	{"kerman", "کرمان", 30.2839, 57.0834},
	{"hamedan", "همدان", 34.7989, 48.5150},
	{"yazd", "یزد", 31.8974, 54.3569},
	{"ardabil", "اردبیل", 38.2498, 48.2933},
	{"bandar-abbas", "بندرعباس", 27.1865, 56.2808},
	{"arak", "اراک", 34.0917, 49.6892},
	{"sari", "ساری", 36.5633, 53.0601},
	{"gorgan", "گرگان", 36.8427, 54.4439},
	{"sanandaj", "سنندج", 35.3219, 46.9862},
	{"qazvin", "قزوین", 36.2688, 50.0041},
	{"bushehr", "بوشهر", 28.9234, 50.8203},
	{"kish", "کیش", 26.5579, 53.9801},
}

// CityBySlug finds a city by its slug.
func CityBySlug(slug string) (City, bool) {
	for _, c := range Cities {
		if c.Slug == slug {
			return c, true
		}
	}
	return City{}, false
}
