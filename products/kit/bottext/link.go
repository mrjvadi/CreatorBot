package bottext

import (
	"net/url"
	"strings"
	"unicode"
)

const maxURL = 2048

// linkHost is the host of an address an owner may link to: https, an ASCII
// host, no credentials, no placeholder and nothing a browser reads differently.
func linkHost(href string) (string, bool) {
	if !plainAddress(href) {
		return "", false
	}
	u, err := url.Parse(href)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" {
		return "", false
	}
	// A look-alike letter in the host is the classic phishing address.
	host := u.Hostname()
	if !strings.Contains(host, ".") || strings.ContainsFunc(host, notHostRune) {
		return "", false
	}
	return strings.ToLower(host), true
}

func plainAddress(href string) bool {
	if len(href) > maxURL || !strings.HasPrefix(href, "https://") || strings.ContainsAny(href, "{}\\\"<>`") {
		return false
	}
	return !strings.ContainsFunc(href, func(r rune) bool { return unicode.IsSpace(r) || hidden(r) || r == zwnj || r == zwj })
}

func notHostRune(r rune) bool {
	return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-')
}
