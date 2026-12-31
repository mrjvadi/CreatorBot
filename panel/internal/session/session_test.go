package session

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func issue(t *testing.T, m *Manager, id int64, now time.Time) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	m.Issue(w, id, now)
	for _, c := range w.Result().Cookies() {
		if c.Name == Name || c.Name == LegacyName {
			return c
		}
	}
	t.Fatal("no cookie")
	return nil
}

func read(m *Manager, c *http.Cookie, now time.Time) int64 {
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(c)
	return m.Read(r, now)
}

func TestRoundTripAndExpiry(t *testing.T) {
	m, err := New([]byte(strings.Repeat("k", 32)), true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	c := issue(t, m, 42, now)
	if got := read(m, c, now.Add(time.Hour)); got != 42 {
		t.Fatalf("read %d", got)
	}
	if got := read(m, c, now.Add(TTL)); got != 0 {
		t.Fatalf("expired cookie read as %d", got)
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("flags: %+v", c)
	}
}

func TestTamperingAndOtherSecrets(t *testing.T) {
	m, _ := New([]byte(strings.Repeat("k", 32)), false)
	other, _ := New([]byte(strings.Repeat("z", 32)), false)
	now := time.Unix(1_800_000_000, 0)
	c := issue(t, m, 42, now)

	if read(other, c, now) != 0 {
		t.Fatal("another hub's secret read our cookie")
	}
	parts := strings.Split(c.Value, ".")
	forged := &http.Cookie{Name: Name, Value: "43." + parts[1] + "." + parts[2]}
	if read(m, forged, now) != 0 {
		t.Fatal("changed id accepted")
	}
	for _, v := range []string{"", "42", "42.1.2.3", "x.y.z", parts[0] + "." + parts[1] + "."} {
		if read(m, &http.Cookie{Name: Name, Value: v}, now) != 0 {
			t.Fatalf("malformed %q accepted", v)
		}
	}
	if m.Read(httptest.NewRequest("GET", "/", nil), now) != 0 {
		t.Fatal("no cookie read as someone")
	}
}

func TestShortSecretRefused(t *testing.T) {
	if _, err := New([]byte("short"), true); err == nil {
		t.Fatal("accepted")
	}
}

func TestClear(t *testing.T) {
	m, _ := New([]byte(strings.Repeat("k", 32)), true)
	w := httptest.NewRecorder()
	m.Clear(w)
	cs := w.Result().Cookies()
	if len(cs) != 2 {
		t.Fatalf("clear: %+v", cs)
	}
	for _, c := range cs {
		if (c.Name != Name && c.Name != LegacyName) || c.MaxAge >= 0 || c.SameSite != http.SameSiteLaxMode {
			t.Fatalf("clear: %+v", cs)
		}
	}
}

const botA = "0f8fad5b-d9cb-469f-a165-70867728950e"
const botB = "1f8fad5b-d9cb-469f-a165-70867728950e"

func issueBot(t *testing.T, m *Manager, id int64, bot string, now time.Time) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	m.IssueBot(w, id, bot, now)
	for _, c := range w.Result().Cookies() {
		if c.Name == BotName {
			return c
		}
	}
	t.Fatal("no bot cookie")
	return nil
}

func readBot(m *Manager, c *http.Cookie, bot string, now time.Time) int64 {
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(c)
	return m.ReadBot(r, bot, now)
}

func TestBotScopedCookie(t *testing.T) {
	m, _ := New([]byte(strings.Repeat("k", 32)), true)
	now := time.Unix(1_800_000_000, 0)
	c := issueBot(t, m, 42, botA, now)
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/bots/"+botA+"/" {
		t.Fatalf("flags: %+v", c)
	}
	if got := readBot(m, c, botA, now.Add(time.Hour)); got != 42 {
		t.Fatalf("read %d", got)
	}
	if readBot(m, c, botB, now) != 0 {
		t.Fatal("accepted for another bot")
	}
	if readBot(m, c, botA, now.Add(BotTTL)) != 0 {
		t.Fatal("accepted after expiry")
	}
	parts := strings.Split(c.Value, ".")
	forged := *c
	forged.Value = "43." + strings.Join(parts[1:], ".")
	if readBot(m, &forged, botA, now) != 0 {
		t.Fatal("changed id accepted")
	}
	forged.Value = strings.Replace(c.Value, botA, botB, 1)
	if readBot(m, &forged, botB, now) != 0 {
		t.Fatal("rebound bot accepted")
	}
}

// A bot-scoped cookie is never a login, and a login is never a bot cookie.
func TestBotCookieIsNotALoginAndViceVersa(t *testing.T) {
	m, _ := New([]byte(strings.Repeat("k", 32)), true)
	now := time.Unix(1_800_000_000, 0)
	b := issueBot(t, m, 42, botA, now)
	asLogin := &http.Cookie{Name: Name, Value: b.Value}
	if read(m, asLogin, now) != 0 {
		t.Fatal("a bot cookie was read as a login")
	}
	l := issue(t, m, 42, now)
	asBot := &http.Cookie{Name: BotName, Value: l.Value + "." + botA}
	if readBot(m, asBot, botA, now) != 0 {
		t.Fatal("a login cookie was read as a bot cookie")
	}
	// Even re-labelled with a correctly-shaped payload, the MAC is for a login.
	payload := "42." + botA + ".1900000000.n"
	mac := m.sign(payload)
	if readBot(m, &http.Cookie{Name: BotName, Value: payload + "." + mac}, botA, now) != 0 {
		t.Fatal("a login-purpose MAC verified as a bot cookie")
	}
}

// LAW-WEBSEC-01 (A-02/A-10): negative id, old formats, auth_time/version.
func TestNegativeIDAndOldFormatsRefused(t *testing.T) {
	m, _ := New([]byte(strings.Repeat("k", 32)), true)
	now := time.Unix(1_800_000_000, 0)
	exp := now.Add(time.Hour).Unix()
	for _, payload := range []string{
		"-5." + itoa(exp) + "." + itoa(now.Unix()) + ".0.nonce", // negative id, valid MAC
		"0." + itoa(exp) + "." + itoa(now.Unix()) + ".0.nonce",
		"42." + itoa(exp) + ".nonce",       // old 3-part value
		"42." + itoa(exp) + ".nonce.extra", // old 4-part value
	} {
		c := &http.Cookie{Name: Name, Value: payload + "." + m.sign(payload)}
		if read(m, c, now) != 0 {
			t.Fatalf("accepted %q", payload)
		}
	}
	c := issue(t, m, 42, now)
	if c.Name != Name || !strings.HasPrefix(c.Name, "__Host-") {
		t.Fatalf("secure cookie name %q, want __Host- prefix", c.Name)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(c)
	claims, ok := m.ReadClaims(r, now)
	if !ok || claims.TelegramID != 42 || !claims.AuthTime.Equal(now) || claims.Version != 0 {
		t.Fatalf("claims %+v ok=%v", claims, ok)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
