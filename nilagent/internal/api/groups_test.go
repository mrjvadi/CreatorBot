package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestGroupsAreListedChangedAndForgotten(t *testing.T) {
	w := newWorld(t)
	const path = "/api/groups/-1007000000003"
	if _, _, raw := w.do("GET", "/api/groups", ""); !strings.Contains(raw, `"items":[]`) || !strings.Contains(raw, `"reads_all_messages":false`) {
		t.Fatal(raw)
	}
	if _, err := w.store.SeeGroup(context.Background(), -1_007_000_000_003, "Friends", "", "2026-12-25", w.now); err != nil {
		t.Fatal(err)
	}
	code, _, raw := w.do("GET", path, "")
	for _, want := range []string{`"state":"new"`, `"answering":true`, `"daily_limit":200`, `"aliases":[]`, `"adapted":null`, `"context":true`} {
		if code != http.StatusOK || !strings.Contains(raw, want) {
			t.Error(code, "misses", want, raw)
		}
	}
	code, _, raw = w.do("PUT", path, `{"state":"blocked","settings":{"tone":"formal","features":{"web_search":false}}}`)
	if code != http.StatusOK || !strings.Contains(raw, `"answering":false`) || !strings.Contains(raw, `"daily_limit":200`) || !strings.Contains(raw, `"tone":"formal"`) {
		t.Error(code, raw)
	}
	for body, field := range map[string]string{
		`{"state":"gone"}`: "state", `{"settings":{"tone":"rude"}}`: "settings.tone", `{"settings":{"nope":1}}`: "settings.nope",
		`{"settings":{"aliases":null}}`: "settings.aliases", `{"settings":{"daily_limit":"x"}}`: "settings",
	} {
		if code, out, raw := w.do("PUT", path, body); code != http.StatusUnprocessableEntity || out["field"] != field {
			t.Error(body, code, raw)
		}
	}
	if code, _, _ := w.do("GET", "/api/groups/5", ""); code != http.StatusBadRequest {
		t.Error(code)
	}
	if code, _, _ := w.do("DELETE", path, ""); code != http.StatusOK {
		t.Error(code)
	}
	if code, _, _ := w.do("GET", path, ""); code != http.StatusNotFound {
		t.Error(code)
	}
}

func TestAVersion1PanelSavingSettingsKeepsWhatItDoesNotKnow(t *testing.T) {
	w := newWorld(t)
	_, out, _ := w.do("GET", "/api/settings", "")
	if code, _, raw := w.do("PUT", "/api/settings", `{"version":0,"features":{"web_search":true,"open_page":true,"screenshot":true,"memory":true,"reminders":true,"calculator":true,"files":true}}`); code != http.StatusOK ||
		!strings.Contains(raw, `"market_price":true`) {
		t.Fatal(code, raw, out)
	}
	code, _, raw := w.do("PUT", "/api/settings", `{"version":1,"groups":{"enabled":false,"chat_ids":[]}}`)
	if code != http.StatusOK || !strings.Contains(raw, `"mode":"off"`) || !strings.Contains(raw, `"name":"نیل"`) {
		t.Error(code, raw)
	}
	code, _, raw = w.do("PUT", "/api/settings", `{"version":2,"groups":{"enabled":true,"chat_ids":[]}}`)
	if code != http.StatusOK || !strings.Contains(raw, `"mode":"approved"`) {
		t.Error(code, raw)
	}
	if code, _, _ := w.do("PUT", "/api/settings", `{"version":3,"surprise":1}`); code != http.StatusBadRequest {
		t.Error(code)
	}
}
