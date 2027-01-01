package deliver

import (
	"regexp"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/products/kit/lang"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
)

// LAW-MONITOR-02: a monitoring message says in plain words what happened,
// where, and what to do. The raw error text is only a short technical
// detail after that, scrubbed here even though the agent scrubbed it before
// it left its machine: a secret that slipped through must not reach a chat.

const (
	// technicalRunes bounds the raw detail shown under the plain words.
	technicalRunes = 240
	redacted       = "[redacted]"
)

var (
	botTokenRe = regexp.MustCompile(`\b\d{6,}:[A-Za-z0-9_-]{20,}\b`)
	bearerRe   = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]+`)
	kvSecretRe = regexp.MustCompile(`(?i)\b(token|password|passwd|secret|api[_-]?key|authorization|cookie|session|otp|cvv|pin|hash)\b(\s*[:=]\s*)\S+`)
	cardRe     = regexp.MustCompile(`\b(?:\d[ -]?){12,18}\d\b`)
	// A long hex or base64-looking run is a key, a hash or an id nobody
	// reads in a chat; the plain words above it are the message.
	longSecretRe = regexp.MustCompile(`\b[A-Za-z0-9+/=_-]{40,}\b`)
)

// Scrub removes secret-looking values from a raw error line and bounds it.
func Scrub(s string) string {
	s = botTokenRe.ReplaceAllString(s, redacted)
	s = bearerRe.ReplaceAllString(s, "$1 "+redacted)
	s = kvSecretRe.ReplaceAllString(s, "$1$2"+redacted)
	s = cardRe.ReplaceAllString(s, redacted)
	s = longSecretRe.ReplaceAllString(s, redacted)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > technicalRunes {
		s = string(r[:technicalRunes]) + "…"
	}
	return s
}

// causes are the plain words for an error, by what its text mentions; the
// first that matches wins. One list for the alert and the group bot alike.
var causes = []struct { //nolint:gochecknoglobals // never written
	key   string
	words []string
}{
	{"why.token", []string{"unauthorized", "401", "invalid token"}},
	{"why.flood", []string{"too many requests", "429", "flood"}},
	{"why.forbidden", []string{"forbidden", "403", "bot was blocked", "not enough rights"}},
	{"why.webhook", []string{"webhook"}},
	{"why.db", []string{"postgres", "database", "sqlstate", "sql:"}},
	{"why.internal", []string{"nats", "redis", "no responders"}},
	{"why.network", []string{"timeout", "deadline", "connection refused", "connection reset", "no such host", "eof"}},
	{"why.auth", []string{"login", "sign-in", "sign in", "authentication failed", "invalid credentials"}},
	{"why.disk", []string{"no space left", "disk full"}},
	{"why.memory", []string{"out of memory", "oom", "cannot allocate"}},
}

// Why is the plain-words cause of one error group, or of an alert's raw
// message when kind, error and code are empty.
func Why(p lang.Printer, kind, message, errText, code string) string {
	switch kind {
	case monitorv1.EventPanic:
		return p.T("why.crash")
	case "exit":
		return p.T("why.exit")
	}
	text := strings.ToLower(message + " " + errText + " " + code)
	for _, c := range causes {
		for _, w := range c.words {
			if strings.Contains(text, w) {
				return p.T(c.key)
			}
		}
	}
	return p.T("why.other")
}

// persianNames are the owner's names for the platform's services and bot
// products. A slug not listed is shown as it is, as a technical name.
var persianNames = map[string]string{ //nolint:gochecknoglobals // never written
	// Central services.
	"creator": "سازنده و فروشگاه ربات‌ها", "creatord": "سازنده و فروشگاه ربات‌ها",
	"wallet": "کیف پول و پرداخت", "walletd": "کیف پول و پرداخت",
	"panel": "پنل مدیریت", "paneld": "پنل مدیریت",
	"monitor": "مانیتورینگ", "monitord": "مانیتورینگ",
	"ads": "تبلیغات پلتفرم", "adsd": "تبلیغات پلتفرم",
	"agentd": "عامل سرور", "edge": "سرور لبه", "edged": "سرور لبه",
	"postgres": "پایگاه داده اصلی", "redis": "حافظه موقت (ردیس)",
	"dragonfly": "حافظه موقت (دراگون‌فلای)", "nats": "گذرگاه پیام داخلی",
	"mongo": "پایگاه داده مانگو", "log-collector": "جمع‌کننده لاگ قدیمی",
	"webhook-gateway": "دروازه وب‌هوک", "botmanager": "مدیر ربات قدیمی",
	"apimanager": "مدیر API قدیمی", "tgagent": "عامل اکانت تلگرام",
	"nilagent": "نیل", "aigate": "دروازه هوش مصنوعی",
	"platformbots": "ربات‌های پلتفرم", "emojisearch": "جستجوی ایموجی",
	"mediaarchive": "آرشیو رسانه", "groupwatch": "پایش گروه",
	"memberbot": "ربات ممبر پلتفرم",
	// Bot products.
	"guardian": "ربات محافظ", "member": "ربات ممبر", "promo": "ربات تبلیغات مشتری",
	"uploader": "ربات آپلودر", "vpn": "ربات فروش VPN",
	"channel-post": "ربات مدیریت کانال", "paid-subscription": "ربات اشتراک کانال خصوصی",
	"giveaway": "ربات قرعه‌کشی دعوت", "shop-support": "ربات فروشگاه و پشتیبانی",
	"anonymous-chat": "ربات پیام ناشناس", "ai-credit": "ربات هوش مصنوعی اعتباری",
	"digital-shop": "ربات فروشگاه کالای دیجیتال", "downloader": "ربات دانلودر",
	"pvme": "ربات پی‌وی من", "music-bot": "ربات موسیقی",
	"creatorbot": "ربات سازنده", "walletbot": "ربات کیف پول", "adsbot": "ربات تبلیغات",
}

// WhereName is a service or product slug in the reader's language: the Persian
// name with the slug after it in Persian, the slug alone in English, and an
// unknown slug as it is.
func WhereName(p lang.Printer, slug string) string {
	if p.Lang.Code != "fa" {
		return botkit.Esc(slug)
	}
	if fa, ok := persianNames[slug]; ok {
		return fa + " (<code>" + botkit.Esc(slug) + "</code>)"
	}
	return "<code>" + botkit.Esc(slug) + "</code>"
}
