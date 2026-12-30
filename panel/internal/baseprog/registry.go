package baseprog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The catalogue is the single source for three things: the guide the customer
// reads, the keys a bot text may use, and the allowlist of what the public
// API may reach. An endpoint that is not documented here is not reachable by a
// customer token, whatever the baseProg bus carries.
//
// The source of truth for each entry is baseProg's own code
// (baseProg/internal/services/*), not its API.md: a handler marked Internal
// there (currency latest, item, keys, providers, quality ...) is NATS-only by
// design — it names the upstream provider of a price — and so is not offered
// here either.

// Param is one request parameter.
type Param struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"` // string | integer | number | boolean | array
	Required bool     `json:"required"`
	Example  string   `json:"example,omitempty"`
	Help     string   `json:"help"`
	Enum     []string `json:"enum,omitempty"`
}

// ErrorDoc explains one status an endpoint can answer with.
type ErrorDoc struct {
	Status  int    `json:"status"`
	Meaning string `json:"meaning"`
}

// Endpoint is the full documentation of one callable endpoint.
type Endpoint struct {
	Service string `json:"service"`
	Name    string `json:"name"`
	// Method is what the guide shows first; every endpoint accepts GET (query)
	// and POST (JSON body).
	Method        string          `json:"method"`
	Path          string          `json:"path"`
	Title         string          `json:"title"`
	Summary       string          `json:"summary"`
	Params        []Param         `json:"params"`
	SampleRequest string          `json:"sample_request,omitempty"`
	SampleReply   json.RawMessage `json:"sample_response"`
	Errors        []ErrorDoc      `json:"errors"`
	Documented    bool            `json:"documented"`
}

// ServiceDoc is one service's guide.
type ServiceDoc struct {
	Name        string
	Title       string
	Description string
	Endpoints   []Endpoint
	// Probe is the call that shows the service works. Nil: it is not checked
	// automatically, because its calls write, send or upload, or it has none.
	Probe *Probe
}

var (
	nameRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	catalogue []ServiceDoc
	byName    map[string]*ServiceDoc
)

func init() {
	catalogue = buildCatalogue()
	byName = make(map[string]*ServiceDoc, len(catalogue))
	for i := range catalogue {
		s := &catalogue[i]
		byName[s.Name] = s
		for j := range s.Endpoints {
			e := &s.Endpoints[j]
			e.Service = s.Name
			e.Path = "/api/v1/" + s.Name + "/" + e.Name
			e.Documented = true
			if e.Method == "" {
				e.Method = "GET"
			}
			if len(e.Errors) == 0 {
				e.Errors = commonErrors
			}
		}
	}
}

// Catalogue returns every documented service, in display order. The result
// is shared and read-only.
func Catalogue() []ServiceDoc { return catalogue }

// Doc returns one documented service.
func Doc(service string) (*ServiceDoc, bool) {
	s, ok := byName[service]
	return s, ok
}

// NonNil returns s, or a fresh empty slice when s is nil, so a field the
// guide reads as a list is never null in JSON.
func NonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// NormaliseEndpoint returns a copy of e whose list fields are empty slices
// rather than nil. The catalogue entry and its slices are never modified.
func NormaliseEndpoint(e Endpoint) Endpoint {
	e.Params = NonNil(slices.Clone(e.Params))
	e.Errors = NonNil(slices.Clone(e.Errors))
	return e
}

// DocEndpoints returns a service's documented endpoints with non-nil list
// fields, in a slice the caller may keep. The shared catalogue is untouched:
// for example currency.symbols has no parameters, and the copy carries an
// empty list where the catalogue holds nil.
func DocEndpoints(service string) ([]Endpoint, bool) {
	d, ok := Doc(service)
	if !ok {
		return nil, false
	}
	out := make([]Endpoint, 0, len(d.Endpoints))
	for _, e := range d.Endpoints {
		out = append(out, NormaliseEndpoint(e))
	}
	return out, true
}

// Find returns one documented endpoint: the allowlist for customer calls.
func Find(service, endpoint string) (*Endpoint, bool) {
	s, ok := byName[service]
	if !ok {
		return nil, false
	}
	for i := range s.Endpoints {
		if s.Endpoints[i].Name == endpoint {
			return &s.Endpoints[i], true
		}
	}
	return nil, false
}

// ValidName reports whether a service or endpoint name can be one subject
// token: lowercase letters, digits and hyphens only.
func ValidName(s string) bool { return nameRE.MatchString(s) }

// Subject builds the bus subject of an endpoint from validated parts only. It
// never accepts a '.', wildcard or space, so no input can widen it.
func Subject(service, endpoint string) (string, error) {
	if !ValidName(service) || !ValidName(endpoint) {
		return "", fmt.Errorf("baseprog: %q/%q is not a valid endpoint name", trunc(service, 40), trunc(endpoint, 40))
	}
	return "svc.v1." + service + "." + endpoint, nil
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// RequestError is a refusal of the request itself (status 400).
type RequestError struct{ Msg string }

func (e *RequestError) Error() string { return e.Msg }

func badf(format string, a ...any) error { return &RequestError{Msg: fmt.Sprintf(format, a...)} }

// MaxBodyBytes is the largest request body a customer may send.
const MaxBodyBytes = 16 << 10

// BuildRequest turns an HTTP call into the JSON object the service expects,
// the way baseProg's own HTTP transport does: a body, when present, is the
// request; otherwise the query string is folded into a flat object. Unlike
// that transport, every parameter must be one the endpoint documents, query
// values are typed from the documentation (a "5" for an integer becomes 5),
// and a missing required parameter is refused here, before any upstream call.
func BuildRequest(ep *Endpoint, query url.Values, body []byte) ([]byte, error) {
	known := make(map[string]Param, len(ep.Params))
	for _, p := range ep.Params {
		known[p.Name] = p
	}
	obj := map[string]any{}
	if len(bytes.TrimSpace(body)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		if err := dec.Decode(&obj); err != nil || dec.More() {
			return nil, badf("بدنهٔ درخواست باید یک شیء JSON معتبر باشد")
		}
		for k, v := range obj {
			p, ok := known[k]
			if !ok {
				return nil, badf("پارامتر ناشناخته: %s", trunc(k, 40))
			}
			if err := checkJSONType(p, v); err != nil {
				return nil, err
			}
		}
	} else {
		for k, vs := range query {
			p, ok := known[k]
			if !ok {
				return nil, badf("پارامتر ناشناخته: %s", trunc(k, 40))
			}
			if len(vs) == 0 || vs[0] == "" {
				continue
			}
			v, err := coerce(p, vs[0])
			if err != nil {
				return nil, err
			}
			obj[k] = v
		}
	}
	for _, p := range ep.Params {
		if !p.Required {
			continue
		}
		v, ok := obj[p.Name]
		if s, isStr := v.(string); !ok || (isStr && strings.TrimSpace(s) == "") {
			return nil, badf("پارامتر «%s» الزامی است", p.Name)
		}
	}
	if len(obj) == 0 {
		return nil, nil
	}
	return json.Marshal(obj)
}

func coerce(p Param, raw string) (any, error) {
	if len(raw) > 2048 {
		return nil, badf("مقدار «%s» بیش از حد طولانی است", p.Name)
	}
	switch p.Type {
	case "integer":
		n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil {
			return nil, badf("«%s» باید یک عدد صحیح باشد", p.Name)
		}
		return n, nil
	case "number":
		f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err != nil || f != f {
			return nil, badf("«%s» باید یک عدد باشد", p.Name)
		}
		return f, nil
	case "boolean":
		b, err := strconv.ParseBool(strings.TrimSpace(raw))
		if err != nil {
			return nil, badf("«%s» باید true یا false باشد", p.Name)
		}
		return b, nil
	case "array":
		return nil, badf("«%s» فقط در بدنهٔ JSON (POST) پذیرفته می‌شود", p.Name)
	}
	return raw, nil
}

func checkJSONType(p Param, v any) error {
	ok := true
	switch p.Type {
	case "integer", "number":
		_, isNum := v.(json.Number)
		_, isStr := v.(string)
		ok = isNum || isStr
	case "boolean":
		_, isBool := v.(bool)
		_, isStr := v.(string)
		ok = isBool || isStr
	case "array":
		_, ok = v.([]any)
	case "string":
		switch v.(type) {
		case string, json.Number:
		default:
			ok = false
		}
	}
	if !ok {
		return badf("نوع «%s» درست نیست", p.Name)
	}
	return nil
}

var commonErrors = []ErrorDoc{
	{400, "پارامتر نامعتبر یا ناقص"},
	{401, "توکن نامعتبر یا ارسال‌نشده"},
	{404, "موردی پیدا نشد"},
	{429, "سقف درخواست پر شده؛ بعد از Retry-After ثانیه دوباره بفرستید"},
	{502, "سرویس پشتیبان پاسخ درستی نداد"},
	{503, "سرویس پشتیبان فعلاً در دسترس نیست"},
}
