package deliver_test

import (
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/deliver"
	"github.com/mrjvadi/monitor/internal/lang"
)

func faPrinter(t *testing.T) (out struct {
	Render func(monitorv1.Alert, time.Time) string
}) {
	t.Helper()
	bundle, err := lang.New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	p := bundle.Printer("fa")
	out.Render = func(a monitorv1.Alert, now time.Time) string { return deliver.Render(p, a, now) }
	return out
}

// LAW-MONITOR-02: the owner reads what happened, where, how often and what
// to do in Persian; the raw English line is only technical detail.
func TestAnErrorAlertReadsInPlainPersian(t *testing.T) {
	r := faPrinter(t)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	got := r.Render(monitorv1.Alert{Kind: "error", OpenedAt: now, Args: map[string]string{
		"id": "7", "source": "walletd", "count": "40", "errkind": "error",
		"message": "nats: no responders available for request",
	}}, now)
	t.Log("\n" + got)
	for _, want := range []string{
		"خطای تازه در کیف پول و پرداخت", "چه شده:", "یک سرویس داخلی جواب نداد",
		"40 بار", "چه باید کرد:", "جزئیات فنی:",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if strings.Index(got, "چه شده") > strings.Index(got, "no responders") {
		t.Errorf("raw text before the plain words: %q", got)
	}
}

func TestALoginAndALoginFailureReadInPlainPersian(t *testing.T) {
	r := faPrinter(t)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	ok := r.Render(monitorv1.Alert{Kind: "login", OpenedAt: now, Args: map[string]string{
		"method": "telegram", "telegram_id": "100", "name": "علی", "username": "ali",
	}}, now)
	t.Log("\n" + ok)
	for _, want := range []string{"یک نفر وارد سیستم شد", "شناسه تلگرام 100", "علی", "@ali", "ورود با تلگرام", "چه باید کرد:"} {
		if !strings.Contains(ok, want) {
			t.Errorf("login: no %q in %q", want, ok)
		}
	}
	bad := r.Render(monitorv1.Alert{Kind: "login_failed", OpenedAt: now, Args: map[string]string{
		"method": "password", "reason": "bad_password", "telegram_id": "100",
		"claimed": "1", "count": "3",
	}}, now)
	t.Log("\n" + bad)
	for _, want := range []string{"تلاش ناموفق برای ورود", "شناسه ادعاشده 100", "رمز اشتباه بود", "3 بار", "چه باید کرد:"} {
		if !strings.Contains(bad, want) {
			t.Errorf("login failure: no %q in %q", want, bad)
		}
	}
	unknown := r.Render(monitorv1.Alert{Kind: "login_failed", OpenedAt: now, Args: map[string]string{
		"method": "telegram", "reason": "unverified", "telegram_id": "0", "count": "1",
	}}, now)
	if !strings.Contains(unknown, "نامشخص است") || strings.Contains(unknown, "شناسه تلگرام") {
		t.Errorf("unverified identity attributed: %q", unknown)
	}
}

// Negative: no secret planted in the raw error reaches the message.
func TestNoSecretInTheRawErrorReachesTheMessage(t *testing.T) {
	r := faPrinter(t)
	now := time.Now()
	secret := "123456789:AAEfakefakefakefakefakefakefake12"
	got := r.Render(monitorv1.Alert{Kind: "error", OpenedAt: now, Args: map[string]string{
		"id": "9", "source": "creator", "count": "1",
		"message": "telegram unauthorized token=" + secret,
		"error":   "Authorization: Bearer abcdefghijklmnopqrstuvwxyz0123456789 password=hunter2 card 6037 9911 2233 4455",
	}}, now)
	for _, leak := range []string{secret, "abcdefghijklmnopqrstuvwxyz0123456789", "hunter2", "6037"} {
		if strings.Contains(got, leak) {
			t.Errorf("secret %q leaked into %q", leak, got)
		}
	}
	if !strings.Contains(got, "[redacted]") {
		t.Errorf("nothing redacted: %q", got)
	}
}
