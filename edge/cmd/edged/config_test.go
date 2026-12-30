package main

import "testing"

func setEnv(t *testing.T, kv map[string]string) {
	t.Helper()
	for _, k := range []string{"CERT_DIR", "ACME_MODE", "ACME_EMAIL", "BOTS_DOMAIN", "CLOUDFLARE_API_TOKEN", "MAX_BODY_BYTES", "LOG_LEVEL", "TLS_MODE", "HTTP_ADDR"} {
		t.Setenv(k, "")
	}
	for k, v := range kv {
		t.Setenv(k, v)
	}
}

func TestConfigRules(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		ok   bool
	}{
		{"no cert dir", map[string]string{"ACME_MODE": "local"}, false},
		{"production needs email", map[string]string{"CERT_DIR": "/x", "ACME_MODE": "production"}, false},
		{"production ok", map[string]string{"CERT_DIR": "/x", "ACME_EMAIL": "a@b.c"}, true},
		{"wildcard needs token", map[string]string{"CERT_DIR": "/x", "ACME_EMAIL": "a@b.c", "BOTS_DOMAIN": "bots.example"}, false},
		{"wildcard with token", map[string]string{"CERT_DIR": "/x", "ACME_EMAIL": "a@b.c", "BOTS_DOMAIN": "bots.example", "CLOUDFLARE_API_TOKEN": "t"}, true},
		{"local needs nothing else", map[string]string{"CERT_DIR": "/x", "ACME_MODE": "local", "BOTS_DOMAIN": "bots.test"}, true},
		{"bad mode", map[string]string{"CERT_DIR": "/x", "ACME_MODE": "nope"}, false},
		{"tunnel needs a place for its key", map[string]string{"TLS_MODE": "tunnel"}, false},
		{"tunnel with no edge yet", map[string]string{"TLS_MODE": "tunnel", "CERT_DIR": "/x"}, true},
		{"bad tls mode", map[string]string{"TLS_MODE": "none", "CERT_DIR": "/x", "ACME_MODE": "local"}, false},
		{"bad body cap", map[string]string{"CERT_DIR": "/x", "ACME_MODE": "local", "MAX_BODY_BYTES": "-1"}, false},
	}
	for _, c := range cases {
		setEnv(t, c.env)
		_, err := loadConfig()
		if (err == nil) != c.ok {
			t.Errorf("%s: err=%v", c.name, err)
		}
	}
}
