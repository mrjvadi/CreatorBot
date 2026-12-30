package bottext

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"os/exec"
	"strings"
	"testing"
)

// The panel's visual editor must give back exactly what is stored: parse,
// elements and reading them must agree with Parse and Source here.
func TestTheVisualEditorRoundTripsTheStoredSource(t *testing.T) {
	pieces := []string{"<b>", "</b>", "<i>", "</i>", "<u>", "</u>", "<s>", "</s>", "<tg-spoiler>", "</tg-spoiler>",
		"<code>", "</code>", "<pre>", "</pre>", `<tg-emoji emoji-id="5368324170671202286">👍</tg-emoji>`, "</tg-emoji>", `<code class="language-go">`, "<blockquote>", "</blockquote>",
		`<a href="https://t.me/x?a=1&amp;b=2">`, "</a>", "<strong>", "</strong>", "{price}", "{Name}", "{{currency.btc}}",
		"{", "}", "{{", "}}", "<", ">", "&", "&amp;", "&lt;", "&#123;", "&#x1F600;", "\"", "'", " ", "\n",
		"سلام", "قیمت:", "a", "x.y", "-", ".", "/", "#", "😀", "می\u200cروم"}
	random := rand.New(rand.NewPCG(1, 2))
	seen := map[string]bool{}
	var vectors []string
	add := func(src string) {
		if nodes, err := Parse(src); err == nil && !seen[Source(nodes)] {
			seen[Source(nodes)] = true
			vectors = append(vectors, Source(nodes))
		}
	}
	for _, s := range seeds() {
		add(s)
	}
	for range 60000 {
		var b strings.Builder
		for range 1 + random.IntN(8) {
			b.WriteString(pieces[random.IntN(len(pieces))])
		}
		add(b.String())
	}
	in, err := json.Marshal(vectors)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", "../../webkit/dev/bottext/roundtrip.mjs")
	cmd.Stdin = bytes.NewReader(in)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)
}
