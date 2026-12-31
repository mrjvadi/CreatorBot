// Package collector مصرف‌کننده‌ی NATS این سرویس — لاگ‌ها را می‌گیرد، در Mongo
// ذخیره می‌کند، و (اگر تلگرام تنظیم شده باشد) به topic سرویس مربوطه می‌فرستد.
package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mrjvadi/creatorbot/log-collector/internal/store"
	"github.com/mrjvadi/creatorbot/log-collector/internal/telegram"
	"github.com/mrjvadi/creatorbot/shared/pkg/logger"
	"github.com/mrjvadi/creatorbot/shared/pkg/ports"
)

type Collector struct {
	store *store.Store
	tg    *telegram.Notifier
	log   ports.Logger

	// minTelegramLevel حداقل سطحی که به تلگرام هم فرستاده می‌شود (warn/error/fatal).
	// همه‌ی سطوح Warn+ همیشه در Mongo ذخیره می‌شوند؛ این فقط فیلتر تلگرام است.
	minTelegramLevel int

	// topicMu از race بین دو goroutine که هم‌زمان اولین لاگ یک سرویس تازه را
	// می‌بینند جلوگیری می‌کند (وگرنه ممکن است دو topic برای یک سرویس ساخته شود).
	topicMu    sync.Mutex
	topicCache map[string]int // service -> message_thread_id (کش حافظه، پشتیبان از Mongo)
}

func New(st *store.Store, tg *telegram.Notifier, log ports.Logger, minTelegramLevel string) *Collector {
	return &Collector{
		store:            st,
		tg:               tg,
		log:              log,
		minTelegramLevel: parseMinLevel(minTelegramLevel),
		topicCache:       map[string]int{},
	}
}

// levelRank ranks a known level; unknown levels rank 0 and are dropped
// (LAW-MONITOR-01: never promote info/debug/typos to warn).
func levelRank(level string) int {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "warn":
		return 1
	case "error":
		return 2
	case "fatal":
		return 3
	default:
		return 0
	}
}

// parseMinLevel: warn (default) | error | fatal | off. An unrecognised
// value falls back to warn rather than silently disabling alerts.
func parseMinLevel(level string) int {
	if strings.EqualFold(strings.TrimSpace(level), "off") {
		return 99
	}
	if r := levelRank(level); r > 0 {
		return r
	}
	return 1
}

// maxTopics bounds forum-topic creation from forged service names.
const maxTopics = 256

// Handle یک پیام خام از subject logs.events را پردازش می‌کند.
func (c *Collector) Handle(data []byte) {
	if len(data) > 64<<10 {
		return // oversized event: drop, never store unbounded payloads
	}
	var ev logger.LogEvent
	if err := json.Unmarshal(data, &ev); err != nil {
		return
	}
	// LAW-MONITOR-01: never consume our own logs (self-log feedback loop),
	// never accept a forged/invalid service name or an unknown level.
	if ev.Service == "log-collector" || !validService(ev.Service) || levelRank(ev.Level) == 0 {
		return
	}
	ev.Level = strings.ToLower(strings.TrimSpace(ev.Level))
	ev.Message = scrubText(ev.Message)
	ev.Fields = scrubFields(ev.Fields)
	// Clamp sender clock: zero/future timestamps become receive time.
	now := time.Now()
	ts := time.Unix(ev.Timestamp, 0)
	if ev.Timestamp <= 0 || ts.After(now.Add(5*time.Minute)) {
		ts = now
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	entry := &store.LogEntry{
		Service:   ev.Service,
		Level:     ev.Level,
		Message:   ev.Message,
		Fields:    ev.Fields,
		Timestamp: ts,
	}
	if err := c.store.SaveLog(ctx, entry); err != nil {
		c.log.Error("save log entry failed", ports.F("err", err), ports.F("service", ev.Service))
	}

	if c.tg == nil || !c.tg.Enabled() {
		return
	}
	if levelRank(ev.Level) < c.minTelegramLevel {
		return
	}
	c.notifyTelegram(ctx, ev)
}

func (c *Collector) notifyTelegram(ctx context.Context, ev logger.LogEvent) {
	threadID, err := c.topicFor(ctx, ev.Service)
	if err != nil {
		c.log.Error("get/create telegram topic failed", ports.F("err", err), ports.F("service", ev.Service))
		return
	}

	icon := "⚠️"
	switch strings.ToLower(ev.Level) {
	case "error":
		icon = "🛑"
	case "fatal":
		icon = "💀"
	}

	text := fmt.Sprintf("%s <b>%s</b> %s\n<code>%s</code>", icon,
		escapeHTML(strings.ToUpper(ev.Level)), escapeHTML(ev.Service), escapeHTML(ev.Message))
	if len(ev.Fields) > 0 {
		fb, _ := json.MarshalIndent(ev.Fields, "", "  ")
		text += fmt.Sprintf("\n<pre>%s</pre>", escapeHTML(truncateRunes(string(fb), 1500)))
	}
	// Stay under Telegram's 4096-char cap; components are already bounded,
	// this is the final guard and cuts on a rune boundary.
	text = truncateRunes(text, 4000)

	if err := c.tg.SendToTopic(ctx, threadID, text); err != nil {
		c.log.Error("send telegram alert failed", ports.F("err", err), ports.F("service", ev.Service))
	}
}

// topicFor شناسه‌ی topic سرویس را برمی‌گرداند — از کش حافظه، بعد Mongo،
// و در نهایت (اگر هیچ‌کدام نبود) با ساخت یک topic تازه در تلگرام.
func (c *Collector) topicFor(ctx context.Context, service string) (int, error) {
	c.topicMu.Lock()
	defer c.topicMu.Unlock()

	if id, ok := c.topicCache[service]; ok {
		return id, nil
	}
	id, ok, err := c.store.GetTopicID(ctx, service)
	if err != nil {
		return 0, err // a Mongo outage is not "no topic": do not create duplicates
	}
	if ok {
		c.topicCache[service] = id
		return id, nil
	}
	if len(c.topicCache) >= maxTopics {
		return 0, fmt.Errorf("topic cap reached (%d); refusing new service %q", maxTopics, service)
	}

	id, err = c.tg.CreateTopic(ctx, service)
	if err != nil {
		return 0, err
	}
	if err := c.store.SaveTopicID(ctx, service, id); err != nil {
		c.log.Error("save topic mapping failed", ports.F("err", err), ports.F("service", service))
	}
	c.topicCache[service] = id
	return id, nil
}

func escapeHTML(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}
