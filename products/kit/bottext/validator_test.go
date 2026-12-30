package bottext

import (
	"regexp"
	"strings"
	"testing"
)

var (
	openTagRE  = regexp.MustCompile(`^<(b|i|u|s|tg-spoiler|pre|code|blockquote|a href="https://[^"<>]*"|code class="language-[a-z0-9+#-]+")>`)
	closeTagRE = regexp.MustCompile(`^</(b|i|u|s|tg-spoiler|pre|code|blockquote|a)>`)
	refRE      = regexp.MustCompile(`^&(lt|gt|amp|quot);`)
)

// telegramHTML is a strict reading of Telegram's parse_mode=HTML: the tags it
// knows, nested and closed, and every other "<", ">" and "&" escaped. It
// returns the tags in order, which are the message's entities.
func telegramHTML(t testing.TB, s string) []string {
	t.Helper()
	var stack, tags []string
	for i := 0; i < len(s); {
		switch s[i] {
		case '<':
			if m := closeTagRE.FindStringSubmatch(s[i:]); m != nil {
				if len(stack) == 0 || stack[len(stack)-1] != m[1] {
					t.Fatalf("unmatched %s in %q", m[0], s)
				}
				stack = stack[:len(stack)-1]
				tags = append(tags, m[0])
				i += len(m[0])
				continue
			}
			m := openTagRE.FindStringSubmatch(s[i:])
			if m == nil {
				t.Fatalf("unsupported tag at %d in %q", i, s)
			}
			name, _, _ := strings.Cut(m[1], " ")
			if len(stack) > 0 && (stack[len(stack)-1] == "code" || stack[len(stack)-1] == "pre" && name != "code") {
				t.Fatalf("<%s> inside code in %q", name, s)
			}
			stack = append(stack, name)
			tags = append(tags, m[0])
			i += len(m[0])
		case '>':
			t.Fatalf("bare '>' at %d in %q", i, s)
		case '&':
			if !refRE.MatchString(s[i:]) {
				t.Fatalf("bare '&' at %d in %q", i, s)
			}
			i++
		default:
			i++
		}
	}
	if len(stack) > 0 {
		t.Fatalf("unclosed %v in %q", stack, s)
	}
	return tags
}

// visible is the text left after Telegram parses the entities.
func visible(html string) string {
	s := regexp.MustCompile(`<[^<>]*>`).ReplaceAllString(html, "")
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", `"`, "&amp;", "&").Replace(s)
}

// autolinkRE is what Telegram would turn into an entity on its own.
var autolinkRE = regexp.MustCompile(`[@/#$][\p{L}\p{N}_]|\.\p{L}`)
