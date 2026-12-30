package baseprog

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"sync"

	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
)

// A key is the text a customer writes in a bot message as {{key}}: two or
// three lowercase parts, service.name or service.name.arg.
//
//	{{currency.bitcoin}}      price in toman
//	{{currency.bitcoin.usd}}  price in dollars
//	{{weather.tehran}}        current weather
//	{{news.headlines}}        five headlines
//
// The old {{btc_usd}} stays valid for good: texts already saved use it.

var keyRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*(\.[a-z0-9][a-z0-9_-]*){1,2}$`)

// Ref is a parsed key.
type Ref struct{ Service, Name, Arg string }

func (r Ref) String() string {
	if r.Arg != "" {
		return r.Service + "." + r.Name + "." + r.Arg
	}
	return r.Service + "." + r.Name
}

// legacyKeys are placeholders that predate the grammar.
var legacyKeys = map[string]string{"btc_usd": "currency.bitcoin.usd"}

// ParseKey normalises a key as typed and parses it. ok is false for anything
// outside the grammar; nothing is ever built from such text.
func ParseKey(raw string) (Ref, bool) {
	k := strings.ToLower(strings.TrimSpace(raw))
	if alias, ok := legacyKeys[k]; ok {
		k = alias
	}
	if len(k) > panelv1.MaxKeyLen || !keyRE.MatchString(k) {
		return Ref{}, false
	}
	parts := strings.Split(k, ".")
	r := Ref{Service: parts[0], Name: parts[1]}
	if len(parts) == 3 {
		r.Arg = parts[2]
	}
	return r, true
}

// KeyInfo is one key as the guide lists it.
type KeyInfo struct {
	Key         string  `json:"key"`
	Placeholder string  `json:"placeholder"`
	Service     string  `json:"service"`
	Title       string  `json:"title"`
	Help        string  `json:"help"`
	Source      string  `json:"source"` // builtin | operator
	Value       *string `json:"value"`  // live preview; null when unavailable
}

// OperatorKey is a key an operator defined, so a service that has none yet
// can be given keys without a code change.
type OperatorKey struct {
	Key      string         `json:"key"`
	Service  string         `json:"service"`
	Endpoint string         `json:"endpoint"`
	Params   map[string]any `json:"params,omitempty"`
	Path     string         `json:"path"`
	Format   string         `json:"format"` // text | number | list
	Title    string         `json:"title"`
	Help     string         `json:"help,omitempty"`
}

var pathRE = regexp.MustCompile(`^[A-Za-z0-9_.-]{0,100}$`)

// Validate checks an operator key before it is stored or tried.
func (k *OperatorKey) Validate() error {
	k.Key = strings.ToLower(strings.TrimSpace(k.Key))
	k.Service = strings.TrimSpace(k.Service)
	k.Endpoint = strings.TrimSpace(k.Endpoint)
	k.Title = CleanText(k.Title, 80)
	k.Help = CleanText(k.Help, 300)
	ref, ok := ParseKey(k.Key)
	if !ok || ref.Arg != "" || ref.String() != k.Key {
		return badf("شناسهٔ کلید باید به شکل service.name با حروف کوچک انگلیسی، عدد، «_» و «-» باشد")
	}
	if !ValidName(k.Service) || ref.Service != k.Service {
		return badf("بخش اول کلید باید همان نام سرویس باشد")
	}
	if !ValidName(k.Endpoint) || writeLike(k.Endpoint) {
		return badf("endpoint نامعتبر است")
	}
	if k.Format != "text" && k.Format != "number" && k.Format != "list" {
		return badf("قالب باید text، number یا list باشد")
	}
	if !pathRE.MatchString(k.Path) {
		return badf("مسیر مقدار در JSON نامعتبر است (مثلاً price یا articles.0.title)")
	}
	if k.Title == "" {
		return badf("عنوان لازم است")
	}
	if len(k.Params) > 20 {
		return badf("پارامترها بیش از حد است")
	}
	if b, _ := json.Marshal(k.Params); len(b) > 2048 {
		return badf("پارامترها بیش از حد بزرگ است")
	}
	if _, builtin := builtinPlanFor(ref); builtin != statusUnknown {
		return badf("این کلید از قبل در سیستم تعریف شده است")
	}
	return nil
}

// ── built-in keys ──────────────────────────────────────────────────────────

type keyStatus int

const (
	statusOK keyStatus = iota
	statusUnavailable
	statusUnknown
)

// plan is how one key is fetched: which endpoint, which request, which
// formatter. It is built from a validated Ref only.
type plan struct {
	service, endpoint string
	params            map[string]any
	format            formatter
	// fallback is asked when the first request fails or yields nothing.
	fallback map[string]any
}

var currencyArgRE = regexp.MustCompile(`^[a-z]{3,6}$`)

// builtinPlanFor builds the plan of a built-in key. statusUnknown means the
// key is not a built-in one. Currency symbols are not checked here (the
// resolver checks them against the live list).
func builtinPlanFor(r Ref) (plan, keyStatus) {
	switch r.Service {
	case "currency":
		if r.Arg != "" && !currencyArgRE.MatchString(r.Arg) {
			return plan{}, statusUnknown
		}
		p := map[string]any{"symbol": r.Name}
		decimals := -1
		if r.Arg != "" {
			p["currency"] = strings.ToUpper(r.Arg)
			if r.Arg != "irt" && r.Arg != "irr" {
				decimals = 2
			}
		}
		return plan{service: "currency", endpoint: "symbol", params: p, format: priceFormatter(decimals)}, statusOK
	case "weather":
		c, ok := CityBySlug(r.Name)
		if !ok {
			return plan{}, statusUnknown
		}
		switch r.Arg {
		case "", "temp", "feels", "humidity", "wind", "desc":
		default:
			return plan{}, statusUnknown
		}
		return plan{service: "weather", endpoint: "current", params: map[string]any{"lat": c.Lat, "lon": c.Lon}, format: weatherFormatter(r.Arg)}, statusOK
	case "news":
		if r.Arg != "" {
			return plan{}, statusUnknown
		}
		switch r.Name {
		case "latest":
			return plan{service: "news", endpoint: "latest", params: map[string]any{"limit": newsWindow}, format: newsTitles(1)}, statusOK
		case "headlines":
			return plan{service: "news", endpoint: "latest", params: map[string]any{"limit": newsWindow}, format: newsTitles(5)}, statusOK
		}
	case "fortune":
		if r.Arg != "" {
			return plan{}, statusUnknown
		}
		switch r.Name {
		case "hafez":
			return plan{service: "fortune", endpoint: "hafez", format: fortuneFormatter}, statusOK
		case "daily":
			return plan{service: "fortune", endpoint: "daily", format: fortuneFormatter}, statusOK
		}
	case "jokes":
		if r.Name == "random" && r.Arg == "" {
			return plan{service: "jokes", endpoint: "random", params: map[string]any{"count": 1, "language": "fa"}, fallback: map[string]any{"count": 1}, format: jokeFormatter}, statusOK
		}
	case "movies":
		if r.Arg != "" {
			return plan{}, statusUnknown
		}
		switch r.Name {
		case "trending", "upcoming":
			return plan{service: "movies", endpoint: r.Name, params: map[string]any{"limit": 5}, format: listOf("movies", func(m map[string]any) string { return strField(m, "title") })}, statusOK
		}
	case "music":
		if r.Name == "latest" && r.Arg == "" {
			return plan{service: "music", endpoint: "latest", params: map[string]any{"limit": 5}, format: listOf("releases", func(m map[string]any) string {
				t, a := strField(m, "title"), strField(m, "artist_names")
				if a != "" && t != "" {
					return a + " — " + t
				}
				return t
			})}, statusOK
		}
	}
	return plan{}, statusUnknown
}

// priceFormatter reads a symbol reply. The composite "price" is a mean that
// can include a dead source; the "median" of three or more sources is not
// moved by one outlier, so it is used when there are enough samples.
func priceFormatter(decimals int) formatter {
	return func(body []byte) (string, error) {
		m, err := decodeObj(body)
		if err != nil {
			return "", err
		}
		f, ok := asFloat(m["price"])
		if n, _ := asFloat(m["sample_size"]); n >= 3 {
			if med, okm := asFloat(m["median"]); okm && med > 0 {
				f, ok = med, true
			}
		}
		if !ok {
			return "", errNoValue
		}
		d := decimals
		if d >= 0 && f < 1 {
			d = -1
		}
		return FormatNumber(f, d), nil
	}
}

// newsWindow is how many recent articles a news key looks through to find
// Persian titles: feeds marked "fa" often carry English ones.
const newsWindow = 40

func newsTitles(want int) formatter {
	return func(body []byte) (string, error) {
		m, err := decodeObj(body)
		if err != nil {
			return "", err
		}
		arr, _ := m["articles"].([]any)
		var fa, all []string
		for _, it := range arr {
			obj, _ := it.(map[string]any)
			t := CleanText(strField(obj, "title"), 200)
			if t == "" {
				continue
			}
			all = append(all, t)
			if hasPersian(t) {
				fa = append(fa, t)
			}
		}
		pick := fa
		if len(pick) == 0 {
			pick = all
		}
		if len(pick) == 0 {
			return "", errNoValue
		}
		if len(pick) > want {
			pick = pick[:want]
		}
		if want == 1 {
			return pick[0], nil
		}
		lines := make([]string, len(pick))
		for i, t := range pick {
			lines[i] = "• " + t
		}
		return CleanText(strings.Join(lines, "\n"), panelv1.MaxValueRunes), nil
	}
}

var wmoFa = map[int]string{
	0: "صاف", 1: "تقریباً صاف", 2: "نیمه‌ابری", 3: "ابری",
	45: "مه‌آلود", 48: "مه یخ‌زده",
	51: "نم‌نم باران", 53: "نم‌نم باران", 55: "نم‌نم باران شدید", 56: "نم‌نم یخ‌زده", 57: "نم‌نم یخ‌زده",
	61: "باران ضعیف", 63: "باران", 65: "باران شدید", 66: "باران یخ‌زده", 67: "باران یخ‌زده شدید",
	71: "برف ضعیف", 73: "برف", 75: "برف سنگین", 77: "دانه‌های برف",
	80: "رگبار ضعیف", 81: "رگبار", 82: "رگبار شدید", 85: "بارش برف ضعیف", 86: "بارش برف شدید",
	95: "رعدوبرق", 96: "رعدوبرق با تگرگ", 99: "رعدوبرق با تگرگ شدید",
}

func weatherFormatter(arg string) formatter {
	return func(body []byte) (string, error) {
		m, err := decodeObj(body)
		if err != nil {
			return "", err
		}
		cur, _ := m["current"].(map[string]any)
		if cur == nil {
			return "", errNoValue
		}
		temp, okT := asFloat(cur["temperature"])
		code, okC := asFloat(cur["weather_code"])
		desc := wmoFa[int(code)]
		if desc == "" {
			desc = "نامشخص"
		}
		switch arg {
		case "temp":
			if !okT {
				return "", errNoValue
			}
			return FormatNumber(temp, 0), nil
		case "feels":
			f, ok := asFloat(cur["apparent_temperature"])
			if !ok {
				return "", errNoValue
			}
			return FormatNumber(f, 0), nil
		case "humidity":
			f, ok := asFloat(cur["humidity_percent"])
			if !ok {
				return "", errNoValue
			}
			return FormatNumber(f, 0), nil
		case "wind":
			f, ok := asFloat(cur["wind_speed"])
			if !ok {
				return "", errNoValue
			}
			return FormatNumber(f, 0), nil
		case "desc":
			if !okC {
				return "", errNoValue
			}
			return desc, nil
		}
		if !okT || !okC {
			return "", errNoValue
		}
		return FormatNumber(temp, 0) + " درجه، " + desc, nil
	}
}

func strField(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return strings.TrimSpace(s)
}

func firstOf(arrayKey, field string) formatter {
	return func(body []byte) (string, error) {
		m, err := decodeObj(body)
		if err != nil {
			return "", err
		}
		arr, _ := m[arrayKey].([]any)
		if len(arr) == 0 {
			return "", errNoValue
		}
		first, _ := arr[0].(map[string]any)
		s := strField(first, field)
		if s == "" {
			return "", errNoValue
		}
		return CleanText(s, panelv1.MaxValueRunes), nil
	}
}

func listOf(arrayKey string, line func(map[string]any) string) formatter {
	return func(body []byte) (string, error) {
		m, err := decodeObj(body)
		if err != nil {
			return "", err
		}
		arr, _ := m[arrayKey].([]any)
		var lines []string
		for _, it := range arr {
			if obj, ok := it.(map[string]any); ok {
				if s := CleanText(line(obj), 200); s != "" {
					lines = append(lines, "• "+s)
				}
			}
		}
		if len(lines) == 0 {
			return "", errNoValue
		}
		return CleanText(strings.Join(lines, "\n"), panelv1.MaxValueRunes), nil
	}
}

func fortuneFormatter(body []byte) (string, error) {
	m, err := decodeObj(body)
	if err != nil {
		return "", err
	}
	verses, _ := m["verses"].([]any)
	var lines []string
	for _, v := range verses {
		if s, _ := v.(string); strings.TrimSpace(s) != "" {
			lines = append(lines, strings.TrimSpace(s))
		}
	}
	if len(lines) == 0 {
		return "", errNoValue
	}
	return CleanText(strings.Join(lines, "\n"), panelv1.MaxValueRunes), nil
}

func jokeFormatter(body []byte) (string, error) {
	m, err := decodeObj(body)
	if err != nil {
		return "", err
	}
	arr, _ := m["jokes"].([]any)
	if len(arr) == 0 {
		return "", errNoValue
	}
	j, _ := arr[0].(map[string]any)
	if t := strField(j, "text"); t != "" {
		return CleanText(t, panelv1.MaxValueRunes), nil
	}
	s, d := strField(j, "setup"), strField(j, "delivery")
	if s == "" && d == "" {
		return "", errNoValue
	}
	return CleanText(s+"\n"+d, panelv1.MaxValueRunes), nil
}

// ── listing ────────────────────────────────────────────────────────────────

// popular currency symbols come first, in this order, when they exist.
var popularSymbols = []string{"usd", "eur", "tether", "bitcoin", "ethereum", "tron", "gold18", "gold24", "coin_emami", "coin_half", "coin_quarter", "gbp", "aed", "try"}

// popularFa are Persian names for the popular symbols, used when the live
// list carries only an English one.
var popularFa = map[string]string{
	"usd": "دلار آمریکا", "eur": "یورو", "tether": "تتر", "bitcoin": "بیت‌کوین", "ethereum": "اتریوم", "tron": "ترون",
	"gold18": "طلای ۱۸ عیار", "gold24": "طلای ۲۴ عیار", "coin_emami": "سکه امامی", "coin_half": "نیم‌سکه",
	"coin_quarter": "ربع‌سکه", "gbp": "پوند انگلیس", "aed": "درهم امارات", "try": "لیر ترکیه",
}

// SymbolInfo is a currency symbol and the name shown for it.
type SymbolInfo struct{ Symbol, Label string }

// symbolLabel picks the name of a symbol from the live reply: its label, or
// when that is just the slug, the first of "labels". Popular symbols get a
// Persian name even if the feed only has an English one.
func symbolLabel(symbol, label string, labels []string) string {
	label = CleanText(label, 60)
	if label == "" || label == symbol {
		label = ""
		for _, l := range labels {
			if l = CleanText(l, 60); l != "" {
				label = l
				break
			}
		}
	}
	if fa, ok := popularFa[symbol]; ok && !hasPersian(label) {
		label = fa
	}
	if label == "" {
		label = symbol
	}
	return label
}

func currencyKeyInfo(s SymbolInfo) KeyInfo {
	k := "currency." + strings.ToLower(s.Symbol)
	return KeyInfo{
		Key: k, Placeholder: "{{" + k + "}}", Service: "currency", Source: "builtin",
		Title: "قیمت " + s.Label + " (تومان)",
		Help:  "قیمت به تومان، فقط عدد و بدون واحد؛ واحد را خودتان کنارش بنویسید. برای دلار " + "{{" + k + ".usd}}" + " را بنویسید.",
	}
}

var currencyFallback = []SymbolInfo{
	{"usd", "دلار آمریکا"}, {"eur", "یورو"}, {"tether", "تتر"}, {"bitcoin", "بیت‌کوین"},
	{"ethereum", "اتریوم"}, {"tron", "ترون"}, {"gold18", "طلای ۱۸ عیار"}, {"coin_emami", "سکه امامی"},
}

func sortSymbols(in []SymbolInfo) []SymbolInfo {
	out := append([]SymbolInfo(nil), in...)
	rank := map[string]int{}
	for i, p := range popularSymbols {
		rank[p] = i
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, iok := rank[strings.ToLower(out[i].Symbol)]
		rj, jok := rank[strings.ToLower(out[j].Symbol)]
		switch {
		case iok && jok:
			return ri < rj
		case iok != jok:
			return iok
		}
		return strings.ToLower(out[i].Symbol) < strings.ToLower(out[j].Symbol)
	})
	return out
}

// keyList is a service's key list built once, with the lowercase text used
// for searching, so a request only filters and slices.
type keyList struct {
	keys  []KeyInfo
	lower []string
}

func newKeyList(keys []KeyInfo) *keyList {
	l := &keyList{keys: keys, lower: make([]string, len(keys))}
	for i, k := range keys {
		l.lower[i] = k.Key + "\x00" + strings.ToLower(k.Title)
	}
	return l
}

func staticKeys(service string) []KeyInfo {
	mk := func(key, title, help string) KeyInfo {
		return KeyInfo{Key: key, Placeholder: "{{" + key + "}}", Service: service, Title: title, Help: help, Source: "builtin"}
	}
	switch service {
	case "weather":
		out := make([]KeyInfo, 0, len(Cities))
		for _, c := range Cities {
			out = append(out, mk("weather."+c.Slug, "هوای "+c.Title,
				"مثلاً «۱۱ درجه، صاف». فقط دما: {{weather."+c.Slug+".temp}}؛ وضعیت: .desc؛ رطوبت: .humidity؛ باد: .wind؛ دمای احساسی: .feels"))
		}
		return out
	case "news":
		return []KeyInfo{
			mk("news.latest", "تازه‌ترین تیتر خبر", "عنوان آخرین خبر آرشیو."),
			mk("news.headlines", "پنج تیتر خبر", "پنج تیتر آخر، هر کدام در یک خط."),
		}
	case "fortune":
		return []KeyInfo{
			mk("fortune.hafez", "فال حافظ", "یک غزل تصادفی؛ مقدار یک دقیقه ثابت می‌ماند و برای همهٔ کاربران یکی است."),
			mk("fortune.daily", "فال روزانه", "غزل مشترک امروز (به وقت تهران)."),
		}
	case "jokes":
		return []KeyInfo{mk("jokes.random", "جوک تصادفی", "مقدار یک دقیقه ثابت می‌ماند و برای همهٔ کاربران یکی است.")}
	case "movies":
		return []KeyInfo{
			mk("movies.trending", "فیلم‌های پرطرفدار", "پنج فیلم پرطرفدار، هر کدام در یک خط."),
			mk("movies.upcoming", "فیلم‌های به‌زودی", "پنج فیلم در راه اکران، هر کدام در یک خط."),
		}
	case "music":
		return []KeyInfo{mk("music.latest", "تازه‌ترین آلبوم‌ها", "پنج انتشار تازه، هر کدام در یک خط.")}
	}
	return nil
}

// KeysFor lists a service's keys (built-in, then the operator's), filtered by
// q (a substring of key or title), without values. The built-in list is not
// rebuilt per request: currency's is built once per symbol-list refresh.
func (r *Resolver) KeysFor(ctx context.Context, service, q string) []KeyInfo {
	var base *keyList
	if service == "currency" {
		base = r.currencyKeyList(ctx)
	} else {
		base = staticKeyList(service)
	}
	ops := r.operatorKeys(ctx)
	q = strings.ToLower(strings.TrimSpace(q))
	out := make([]KeyInfo, 0, 32)
	for i, k := range base.keys {
		if q == "" || strings.Contains(base.lower[i], q) {
			out = append(out, k)
		}
	}
	for _, k := range ops {
		if k.Service != service {
			continue
		}
		if q == "" || strings.Contains(k.Key, q) || strings.Contains(strings.ToLower(k.Title), q) {
			out = append(out, KeyInfo{Key: k.Key, Placeholder: "{{" + k.Key + "}}", Service: service, Title: k.Title, Help: k.Help, Source: "operator"})
		}
	}
	return out
}

// KeyCount is how many keys a service has (for the service list).
func (r *Resolver) KeyCount(ctx context.Context, service string) int {
	n := 0
	if service == "currency" {
		n = len(r.currencyKeyList(ctx).keys)
	} else {
		n = len(staticKeyList(service).keys)
	}
	for _, k := range r.operatorKeys(ctx) {
		if k.Service == service {
			n++
		}
	}
	return n
}

var staticLists sync.Map // service -> *keyList

func staticKeyList(service string) *keyList {
	if v, ok := staticLists.Load(service); ok {
		return v.(*keyList)
	}
	l := newKeyList(staticKeys(service))
	staticLists.Store(service, l)
	return l
}
