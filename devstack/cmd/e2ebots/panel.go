package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strings"
	"time"
)

// panelc is the operator at the web panel: the same signed callback the
// Telegram login widget produces (scripts/login-url.sh), then the JSON API.
type panelc struct {
	base string
	hc   *http.Client
}

func loginPanel(base, hubToken string, id int64) (*panelc, error) {
	if hubToken == "" {
		return nil, fmt.Errorf("HUB_BOT_TOKEN is required")
	}
	fields := map[string]string{
		"id": fmt.Sprint(id), "first_name": "Operator", "username": fmt.Sprintf("devstack_%d", id),
		"auth_date": fmt.Sprint(time.Now().Unix()),
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var lines []string
	for _, k := range keys {
		lines = append(lines, k+"="+fields[k])
	}
	secret := sha256.Sum256([]byte(hubToken))
	mac := hmac.New(sha256.New, secret[:])
	mac.Write([]byte(strings.Join(lines, "\n")))
	q := url.Values{}
	for k, v := range fields {
		q.Set(k, v)
	}
	q.Set("hash", hex.EncodeToString(mac.Sum(nil)))
	q.Set("next", "/")

	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := hc.Get(base + "/auth/telegram?" + q.Encode())
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("login refused: HTTP %d", resp.StatusCode)
	}
	p := &panelc{base: base, hc: hc}
	var me map[string]any
	if err := p.do("GET", "/api/me", nil, &me); err != nil {
		return nil, fmt.Errorf("session not usable: %w", err)
	}
	return p, nil
}

func (p *panelc) do(method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rdr = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, p.base+path, rdr)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", p.base) // the panel refuses state changes from another origin
	}
	resp, err := p.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("%s %s: %w (%s)", method, path, err, raw)
		}
	}
	return nil
}
