package main

import (
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/testdb"
	"github.com/mrjvadi/platform-sdk-go/netguard"
)

func env() map[string]string {
	return map[string]string{
		"AGENT_BOT_TOKEN_FILE": "/run/token", "LLM_API_KEY": "sk", "DATABASE_URL": "postgres://x",
		"PLATFORM_PUBLIC_KEY": hex.EncodeToString(make([]byte, 32)), "PLATFORM_ADMINS": "5000000001, 2",
	}
}

func load(m map[string]string) (config, error) {
	return loadConfig(func(k string) string { return m[k] }, func(p string) ([]byte, error) {
		if p == "/run/token" {
			return []byte("1:abc\n"), nil
		}
		return nil, errors.New("no file")
	})
}

func TestConfigurationDefaultsAndFiles(t *testing.T) {
	c, err := load(env())
	if err != nil {
		t.Fatal(err)
	}
	if c.token != "1:abc" || c.llmBase != "http://9router:20128/v1" || c.model != "aiFree" || c.adminAddr != ":8101" || c.health != ":8100" || len(c.admins) != 2 {
		t.Errorf("%q %q %q", c.llmBase, c.model, c.adminAddr)
	}
	for _, name := range []string{"AGENT_BOT_TOKEN_FILE", "DATABASE_URL", "PLATFORM_PUBLIC_KEY", "PLATFORM_ADMINS"} {
		m := env()
		delete(m, name)
		if _, err := load(m); err == nil {
			t.Error("accepted without", name)
		}
	}
	m := env()
	m["AGENT_BOT_TOKEN_FILE"] = "/missing"
	if _, err := load(m); err == nil || strings.Contains(err.Error(), "/missing") {
		t.Error(err)
	}
}

func TestMuseTokenIsOptionalIndependentAndRedacted(t *testing.T) {
	m := env()
	m["NIL_MUSE_TOKEN"] = strings.Repeat("d3", 32)
	c, err := load(m)
	if err != nil || c.museToken != m["NIL_MUSE_TOKEN"] {
		t.Fatal("muse token was not loaded", err)
	}
	found := false
	for _, value := range c.secrets() {
		found = found || value == c.museToken
	}
	if !found {
		t.Fatal("muse token omitted from leak filter")
	}
}

func TestTheServiceWiresWithAndWithoutSearchAndBrowser(t *testing.T) {
	st, err := store.Open(context.Background(), testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	c, err := load(env())
	if err != nil {
		t.Fatal(err)
	}
	p, err := wire(c, st, &netguard.Guard{}, nil, slog.New(slog.DiscardHandler))
	if err != nil || p.probe.Search != nil || p.probe.Browser != nil || p.api.Tools.Search != nil || p.api.Tools.Browser != nil {
		t.Fatal("unset dependencies must be nil, not typed nil pointers:", err)
	}
	c.searxURL, c.browserURL = "http://searx", "http://browser"
	p, err = wire(c, st, &netguard.Guard{}, nil, slog.New(slog.DiscardHandler))
	if err != nil || p.api.Tools.Search == nil || p.api.Tools.Browser == nil {
		t.Fatal(err)
	}
}

// service returns one service of the compose file.
func service(t *testing.T, doc, name string) string {
	m := regexp.MustCompile(`(?ms)^  ` + name + `:\n(.*?)(^  [a-z]|^[a-z]|\z)`).FindStringSubmatch(doc)
	if m == nil {
		t.Fatal("no service", name)
	}
	if !strings.Contains(m[1], "<<: *confined") {
		return m[1]
	}
	shared := regexp.MustCompile(`(?ms)^x-confined: &confined\n(.*?)^$`).FindStringSubmatch(doc)
	if shared == nil {
		t.Fatal("no x-confined block")
	}
	return m[1] + shared[1]
}

func TestTheDeploymentConfinesTheBrowserAndHoldsNoBusCredential(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/compose.nilagent.yml")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	browser := service(t, doc, "nilagent-browser")
	if !strings.Contains(browser, "networks: [agent-browser]") || !strings.Contains(browser, "--proxy-server=http://nilagentd:3128") ||
		!strings.Contains(browser, "--proxy-bypass-list=<-loopback>") {
		t.Error("the browser must reach only the proxy:", browser)
	}
	if !regexp.MustCompile(`agent-browser:\n    internal: true`).MatchString(doc) {
		t.Error("agent-browser must be internal")
	}
	for _, name := range []string{"nilagentd", "nilagent-searxng", "nilagent-browser"} {
		s := service(t, doc, name)
		for _, want := range []string{"cap_drop: [ALL]", "no-new-privileges:true", "read_only: true", "mem_limit:", "max-size:"} {
			if !strings.Contains(s, want) {
				t.Errorf("%s misses %q", name, want)
			}
		}
		for _, never := range []string{"NATS", "SERVICE_HMAC_SECRET", "nats-auth", "ports:"} {
			if strings.Contains(s, never) {
				t.Errorf("%s holds %q", name, never)
			}
		}
	}
	for _, image := range regexp.MustCompile(`image: ((?:searxng|chromedp)\S+)`).FindAllStringSubmatch(doc, -1) {
		if !regexp.MustCompile(`@sha256:[0-9a-f]{64}$`).MatchString(image[1]) {
			t.Error("not pinned by digest:", image[1])
		}
	}
}
