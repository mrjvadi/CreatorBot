package webpage

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/netguard"
)

func TestOnlyTheVisibleWordsAreReadInAnyCharset(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=windows-1256")
		// "سلام" in windows-1256.
		_, _ = io.WriteString(w, "<html><head><title>T</title><style>x{}</style></head><body><nav>menu</nav><script>evil()</script><p>\xd3\xe1\xc7\xe3</p><div hidden>secret</div><footer>foot</footer></body></html>")
	}))
	defer srv.Close()
	guard := &netguard.Guard{Allow: func(a netip.AddrPort) bool { return a.Addr().IsLoopback() }}
	p, err := NewReader(netguard.NewFetcher(guard, 5*time.Second)).Read(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "T" || p.Text != "سلام" {
		t.Errorf("%q %q", p.Title, p.Text)
	}
	if _, text := Extract([]byte("<article>" + strings.Repeat("word ", 200) + "</article><p>other</p>")); strings.Contains(text, "other") {
		t.Error("the article is not preferred")
	}
}
