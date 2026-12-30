//go:build edgee2e

// Command dockerfilter stands where docker-socket-proxy does in the end-to-end
// proof (edge/e2e-out.sh). It lets the agent under test see and touch only
// containers it made itself: each gets a mark when created, lists are filtered
// by it and everything else on the machine is refused.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"
)

const mark = "zz.edge.e2e"

var (
	versioned = regexp.MustCompile(`^/v[0-9.]+`)
	container = regexp.MustCompile(`^/containers/([^/]+)(/[a-z]+)?$`)
)

func engine() *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", "/var/run/docker.sock")
	}}
}

// ours reports whether the container exists and whether it carries the mark.
func ours(tr *http.Transport, name string) (found, mine bool) {
	res, err := (&http.Client{Transport: tr}).Get("http://docker/containers/" + url.PathEscape(name) + "/json")
	if err != nil {
		return true, false
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusNotFound {
		return false, false
	}
	var c struct {
		Config struct{ Labels map[string]string }
	}
	if json.NewDecoder(res.Body).Decode(&c) != nil {
		return true, false
	}
	return true, c.Config.Labels[mark] == "1"
}

// onlyMarked adds the mark to the label filter of a container list.
func onlyMarked(r *http.Request) {
	q := r.URL.Query()
	filters := map[string]any{}
	_ = json.Unmarshal([]byte(q.Get("filters")), &filters)
	labels := []any{mark + "=1"}
	switch have := filters["label"].(type) {
	case []any:
		labels = append(labels, have...)
	case map[string]any:
		for label := range have {
			labels = append(labels, label)
		}
	}
	filters["label"] = labels
	raw, _ := json.Marshal(filters)
	q.Set("filters", string(raw))
	r.URL.RawQuery = q.Encode()
}

// markNew puts the mark on a container being created.
func markNew(r *http.Request) bool {
	var body map[string]any
	if json.NewDecoder(r.Body).Decode(&body) != nil {
		return false
	}
	labels, _ := body["Labels"].(map[string]any)
	if labels == nil {
		labels = map[string]any{}
	}
	labels[mark] = "1"
	body["Labels"] = labels
	raw, _ := json.Marshal(body)
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	return true
}

// allow decides about one request and may rewrite it.
func allow(tr *http.Transport, r *http.Request) bool {
	path := versioned.ReplaceAllString(r.URL.Path, "")
	switch {
	case path == "/containers/json":
		onlyMarked(r)
		return true
	case path == "/containers/create":
		return r.Method == http.MethodPost && markNew(r)
	}
	if m := container.FindStringSubmatch(path); m != nil {
		found, mine := ours(tr, m[1])
		return mine || !found
	}
	get := r.Method == http.MethodGet || r.Method == http.MethodHead
	return get && (path == "/_ping" || path == "/version" || path == "/info" || path == "/events" ||
		strings.HasPrefix(path, "/images/") || strings.HasPrefix(path, "/networks"))
}

func main() {
	tr := engine()
	proxy := &httputil.ReverseProxy{Transport: tr, FlushInterval: -1, Rewrite: func(p *httputil.ProxyRequest) {
		p.Out.URL.Scheme, p.Out.URL.Host = "http", "docker"
	}}
	log.Fatal(http.ListenAndServe(":2375", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allow(tr, r) {
			log.Println("refused", r.Method, r.URL.Path)
			http.Error(w, `{"message":"refused by the test filter"}`, http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(w, r)
	})))
}
