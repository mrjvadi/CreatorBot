package hub

import (
	"context"
	"io"
	"net/http"
	"strings"
	"time"
)

const museStatusLimit = 64 << 10

var museStatusClient = &http.Client{
	Timeout:       90 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// museStatus is a bearer-only consumer endpoint. It never creates an operator
// identity or forwards a panel session, even when one accompanies the request.
func (h *Hub) museStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	path, method, limit := "/muse/v1/status", http.MethodGet, int64(museStatusLimit)
	switch r.URL.Path {
	case "/muse/v1/workspace":
		path = r.URL.Path
		limit = 2 << 20
	case "/muse/v1/policy", "/muse/v1/chat":
		path = r.URL.Path
		method = http.MethodPost
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		fail(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	auth := r.Header.Values("Authorization")
	if len(auth) != 1 || !museBearer(auth[0]) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		fail(w, http.StatusUnauthorized, "a bearer token is required")
		return
	}
	if h.cfg.AgentURL == nil {
		fail(w, http.StatusServiceUnavailable, "the agent is not configured")
		return
	}
	target := *h.cfg.AgentURL
	target.Path, target.RawPath, target.RawQuery, target.Fragment = path, "", "", ""
	target.User, target.ForceQuery = nil, false
	timeout := 10 * time.Second
	if path == "/muse/v1/chat" {
		timeout = 90 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	var bodyReader io.Reader
	if method == http.MethodPost {
		if r.Header.Get("Content-Type") != "application/json" {
			fail(w, 415, "JSON required")
			return
		}
		bodyReader = http.MaxBytesReader(w, r.Body, 32768)
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), bodyReader)
	if err != nil {
		fail(w, http.StatusBadGateway, "the agent service is not reachable right now")
		return
	}
	req.Header.Set("Authorization", auth[0])
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := museStatusClient.Do(req)
	if err != nil {
		fail(w, http.StatusBadGateway, "the agent service is not reachable right now")
		return
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(body)) > limit || res.StatusCode >= 300 && res.StatusCode < 400 {
		fail(w, http.StatusBadGateway, "the agent service returned an invalid response")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(res.StatusCode)
	_, _ = w.Write(body)
}

func museBearer(value string) bool {
	if len(value) <= 7 || len(value) > 4096 || !strings.EqualFold(value[:7], "Bearer ") {
		return false
	}
	padding := false
	for _, c := range value[7:] {
		if c == '=' {
			padding = true
			continue
		}
		if padding || !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-._~+/", c)) {
			return false
		}
	}
	return value[7] != '='
}
