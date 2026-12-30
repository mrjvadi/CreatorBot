package scrub_test

import (
	"strings"
	"testing"

	"github.com/mrjvadi/agentmanager/internal/scrub"
)

// Every secret here is made up.
const (
	botToken = "7412589630:AAHq1ZxkFAKE-fake_FAKEfakeFAKE012345"
	jwt      = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjMifQ.c2lnbmF0dXJlZmFrZQ"
	nkey     = "SUAMFAKEFAKEFAKEFAKEFAKEFAKEFAKEFAKEFAKEFAKEFAKEFAKE234567"
	hexKey   = "9f2c4b7a1d8e6035c4a9b2f17e8d0c6a5b3f9e1d2c4a6b8f0e2d4c6a8b0f1e3d"
)

func TestNoSecretSurvives(t *testing.T) {
	cases := map[string]struct {
		in    string
		leaks []string
	}{
		"bot token":          {"getMe failed for " + botToken, []string{botToken, "AAHq1Zxk"}},
		"telegram URL":       {`Post "https://api.telegram.org/bot` + botToken + `/sendMessage": timeout`, []string{"AAHq1Zxk"}},
		"postgres DSN":       {"dial postgres://wallet_app:s3cr3tPw@cb-postgres:5432/wallet?sslmode=disable failed", []string{"s3cr3tPw", "wallet_app:"}},
		"keyword DSN":        {"connect host=db user=app password=hunter2hunter dbname=x", []string{"hunter2hunter"}},
		"redis without user": {"redis://:topsecretpw@redis:6379/0 refused", []string{"topsecretpw"}},
		"scheme-less DSN":    {"open root:pa55word@tcp(db:3306)/x", []string{"pa55word"}},
		"authorization":      {"request had Authorization: Bearer abc.def.ghi and more", []string{"abc.def.ghi"}},
		"bearer alone":       {"rejected bearer sk-live-000111222", []string{"sk-live-000111222"}},
		"api key header":     {"X-Api-Key: ak_live_shortish", []string{"ak_live_shortish"}},
		"key value":          {`bad config api_key=Ab12Cd34 secret: "two words here" token='q1w2e3'`, []string{"Ab12Cd34", "two words here", "q1w2e3"}},
		"json inside text":   {`body {"bot_token":"abcDEF","service_key":"zzz999"}`, []string{"abcDEF", "zzz999"}},
		"url query":          {"GET https://pay.example/callback?authority=A000123&sig=ffee", []string{"A000123", "ffee"}},
		"invite link":        {"cannot join https://t.me/+AbCdEfGhIjKl", []string{"AbCdEfGhIjKl"}},
		"jwt":                {"session " + jwt + " expired", []string{jwt, "c2lnbmF0"}},
		"nkey seed":          {"nats: bad seed " + nkey, []string{nkey}},
		"hmac hex":           {"mismatch " + hexKey, []string{hexKey, "9f2c4b7a"}},
		"base64 key":         {"key material dGhpcyBpcy/BhIGZha2UgS2V5IGZvciB0ZXN0czEyMw== x", []string{"dGhpcyBpcy"}},
		"email":              {"user ali.rezaei+x@example.co.uk not found", []string{"ali.rezaei", "example.co.uk"}},
		"ids and phones":     {"user 5123456789 phone +989121234567", []string{"5123456789", "989121234567"}},
		"typed message":      {`unknown command "please send me the file now"`, []string{"please send me"}},
		"persian name":       {"cannot message علی رضایی today", []string{"علی", "رضایی"}},
		"pem":                {"bad key -----BEGIN PRIVATE KEY----- MIIEvQIBADAN", []string{"MIIEvQ"}},
		"public address":     {"dial tcp 203.0.113.7:443: refused", []string{"203.0.113.7"}},
	}
	s := scrub.New()
	for name, c := range cases {
		got := s.Text(c.in, 2000)
		for _, leak := range c.leaks {
			if strings.Contains(got, leak) {
				t.Errorf("%s: %q survived in %q", name, leak, got)
			}
		}
	}
}

func TestOrdinaryErrorTextSurvives(t *testing.T) {
	s := scrub.New()
	for _, in := range []string{
		"context deadline exceeded",
		`duplicate key value violates unique constraint "codes_slug_key"`,
		"nats: no responders available for request on svc.v1.wallet.balance",
		"github.com/mrjvadi/products/uploader/internal/bot.(*Bot).deliver",
		"dial tcp: lookup cb-postgres: no such host",
	} {
		if got := s.Text(in, 2000); got != in {
			t.Errorf("changed %q into %q", in, got)
		}
	}
}

func TestAContainersOwnSecretsGoWhateverTheirShape(t *testing.T) {
	env := []string{
		"SERVICE_HMAC_SECRET=correct horse",
		"PRODUCT_SETTINGS={\"bot_token\":\"plainvalue1\",\"nested\":{\"gateway\":\"plainvalue2\"}}",
		"DB_DSN=postgres://u:plainpw9@db/x",
		"NATS_URL=nats://nats:4222",
		"LANG=fa",
	}
	s := scrub.New(scrub.FromEnv(env)...)
	got := s.Text("correct horse plainvalue1 plainvalue2 plainpw9 at nats://nats:4222", 500)
	for _, leak := range []string{"correct horse", "plainvalue1", "plainvalue2", "plainpw9"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q survived in %q", leak, got)
		}
	}
	if !strings.Contains(got, "nats://nats:4222") {
		t.Errorf("an address without credentials was hidden: %q", got)
	}
}

func TestTextIsBoundedOnARuneBoundary(t *testing.T) {
	got := scrub.New().Text(strings.Repeat("é…", 100), 11)
	if len(got) > 11+len("…") || !strings.HasSuffix(got, "…") {
		t.Fatalf("%q", got)
	}
}
