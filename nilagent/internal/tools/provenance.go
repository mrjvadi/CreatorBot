package tools

import (
	"net/url"
	"regexp"
	"strings"
)

// Once a run has read other people's text, that text may try to make the model
// open an address with the person's words in it. So from then on only an
// address that already appeared, letter for letter, in what the person wrote or
// in a tool's result may be opened: none can be built.

var addressRE = regexp.MustCompile(`(?i)\b(?:https?://[^\s<>()"'«»]+|(?:[a-z0-9-]+\.)+[a-z]{2,}(?:/[^\s<>()"'«»]*)?)`)

// key is an address without what does not change where it leads.
func key(raw string) (string, bool) {
	raw = strings.TrimRight(strings.TrimSpace(raw), ".,;:!?،؛؟]}")
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", false
	}
	k := strings.ToLower(u.Host) + strings.TrimSuffix(u.EscapedPath(), "/")
	if u.RawQuery != "" {
		k += "?" + u.RawQuery
	}
	return k, true
}

// see remembers every address that appears in text.
func (s *Session) see(text string) {
	for _, m := range addressRE.FindAllString(text, 200) {
		if k, ok := key(m); ok {
			s.mu.Lock()
			s.seen[k] = true
			s.mu.Unlock()
		}
	}
}

// address is the URL the model asked for, when it may be opened now.
func (s *Session) address(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw != "" && !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	k, ok := key(raw)
	if !ok {
		return "", errText("that is not a web address")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// A query string the model wrote itself could carry words away.
	if strings.Contains(k, "?") && !s.seen[k] {
		return "", errText("do not add a query string to an address; open an address exactly as it appeared, or search for it")
	}
	if s.strict && !s.seen[k] {
		return "", errText("after reading outside content, only an address that appears in the user's message or in a tool result can be opened; copy it exactly, or search for it")
	}
	return raw, nil
}

// outAddressRE matches what Telegram would make a link of and that could carry
// words: a scheme, "www.", or a host followed by a path or a query.
var outAddressRE = regexp.MustCompile(`(?i)\b(?:https?://|tg://|www\.)[^\s<>()\[\]"'«»]+|\b(?:[a-z0-9-]+\.)+[a-z]{2,}[/?][^\s<>()\[\]"'«»]*[^\s<>()\[\]"'«».,;:!?/]`)

// Links keeps in an answer only the addresses that were in the person's words or
// in a tool's result, so that none can be made up to carry words away.
func (s *Session) Links(answer string) string {
	return outAddressRE.ReplaceAllStringFunc(answer, func(found string) string {
		k, ok := key(found)
		s.mu.Lock()
		defer s.mu.Unlock()
		if ok && s.seen[k] {
			return found
		}
		tail := found[len(strings.TrimRight(found, ".,;:!?،؛؟")):]
		return "[…]" + tail
	})
}
