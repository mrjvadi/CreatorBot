package collector

import (
	"regexp"
	"strings"
)

// LAW-MONITOR-01 / LAW-OBS-01: scrubbing has no switch. Anything stored in
// Mongo or sent to Telegram passes through here first.

const (
	maxMessageRunes = 2000
	maxFieldRunes   = 1000
	maxFields       = 32
	redacted        = "[redacted]"
)

var (
	// Telegram bot token shape: <digits>:<35-ish url-safe chars>.
	botTokenRe = regexp.MustCompile(`\b\d{6,}:[A-Za-z0-9_-]{20,}\b`)
	bearerRe   = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]+`)
	// key=value / key: value for secret-ish keys inside free text.
	kvSecretRe = regexp.MustCompile(`(?i)\b(token|password|passwd|secret|api[_-]?key|authorization|cookie|session|otp|cvv|pin)\b(\s*[:=]\s*)\S+`)
	// Long digit runs (card/PAN-like), optionally space/dash separated.
	cardRe       = regexp.MustCompile(`\b(?:\d[ -]?){12,18}\d\b`)
	serviceRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	sensitiveKey = []string{
		"token", "password", "passwd", "secret", "api_key", "apikey", "api-key",
		"authorization", "auth", "cookie", "session", "otp", "cvv", "pin",
		"card", "pan", "private", "credential", "mnemonic", "seed",
	}
)

func validService(s string) bool { return serviceRe.MatchString(s) }

func scrubText(s string) string {
	s = botTokenRe.ReplaceAllString(s, redacted)
	s = bearerRe.ReplaceAllString(s, "$1 "+redacted)
	s = kvSecretRe.ReplaceAllString(s, "$1$2"+redacted)
	s = cardRe.ReplaceAllString(s, redacted)
	return truncateRunes(s, maxMessageRunes)
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…[truncated]"
}

func isSensitiveKey(k string) bool {
	k = strings.ToLower(k)
	for _, bad := range sensitiveKey {
		if strings.Contains(k, bad) {
			return true
		}
	}
	return false
}

// scrubFields returns a scrubbed copy; the caller's map is never mutated.
// Nested maps/slices are walked with a depth cap.
func scrubFields(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	n := 0
	for k, v := range in {
		if n >= maxFields {
			out["_truncated_fields"] = true
			break
		}
		n++
		if isSensitiveKey(k) {
			out[k] = redacted
			continue
		}
		out[k] = scrubValue(v, 0)
	}
	return out
}

func scrubValue(v any, depth int) any {
	if depth > 4 {
		return redacted
	}
	switch t := v.(type) {
	case string:
		return truncateRunes(scrubText(t), maxFieldRunes)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			if isSensitiveKey(k) {
				out[k] = redacted
				continue
			}
			out[k] = scrubValue(e, depth+1)
		}
		return out
	case []any:
		if len(t) > 32 {
			t = t[:32]
		}
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = scrubValue(e, depth+1)
		}
		return out
	default:
		return v
	}
}
