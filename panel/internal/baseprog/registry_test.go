package baseprog

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestCatalogueCoversEveryDocumentedEndpoint(t *testing.T) {
	want := map[string][]string{
		"currency":    {"symbols", "symbol", "history"},
		"news":        {"latest", "search", "item"},
		"movies":      {"trending", "upcoming", "latest", "search", "item", "changes"},
		"music":       {"latest", "search", "release", "recording", "artist", "changes"},
		"jokes":       {"random", "search", "item", "categories"},
		"fortune":     {"hafez", "daily", "item", "about"},
		"weather":     {"geocode", "current", "forecast", "air-quality"},
		"dictionary":  {"lookup", "related", "search", "languages"},
		"translation": {"translate", "detect", "languages"},
		"chart":       {"get"},
	}
	for svc, eps := range want {
		doc, ok := Doc(svc)
		if !ok {
			t.Fatalf("service %s is not documented", svc)
		}
		if doc.Title == "" || doc.Description == "" {
			t.Errorf("%s: missing Persian title/description", svc)
		}
		for _, e := range eps {
			if _, ok := Find(svc, e); !ok {
				t.Errorf("%s.%s is not in the catalogue", svc, e)
			}
		}
		if len(doc.Endpoints) != len(eps) {
			t.Errorf("%s documents %d endpoints, want %d", svc, len(doc.Endpoints), len(eps))
		}
	}
	if len(Catalogue()) != len(want) {
		t.Errorf("catalogue has %d services", len(Catalogue()))
	}
}

func TestEveryEndpointIsWellFormed(t *testing.T) {
	types := map[string]bool{"string": true, "integer": true, "number": true, "boolean": true, "array": true}
	for _, s := range Catalogue() {
		for _, e := range s.Endpoints {
			id := s.Name + "." + e.Name
			if e.Path != "/api/v1/"+s.Name+"/"+e.Name || !e.Documented || e.Service != s.Name {
				t.Errorf("%s: path/service/documented = %q %q %v", id, e.Path, e.Service, e.Documented)
			}
			if e.Title == "" || e.Summary == "" || len(e.Errors) == 0 {
				t.Errorf("%s: missing title, summary or errors", id)
			}
			var v any
			if err := json.Unmarshal(e.SampleReply, &v); err != nil {
				t.Errorf("%s: sample response is not JSON: %v", id, err)
			}
			for _, p := range e.Params {
				if !types[p.Type] || p.Name == "" || p.Help == "" {
					t.Errorf("%s: param %+v is incomplete", id, p)
				}
			}
			if !ValidName(s.Name) || !ValidName(e.Name) {
				t.Errorf("%s: name is not a subject token", id)
			}
		}
	}
}

func TestEndpointsBaseProgKeepsInternalAreNotOffered(t *testing.T) {
	for _, e := range []string{"latest", "item", "keys", "providers", "quality", "history-raw", "history-rollup", "symbol-create", "symbol-update", "symbol-delete", "symbol-get"} {
		if _, ok := Find("currency", e); ok {
			t.Errorf("currency.%s names a price provider or writes the catalogue; a customer token must not reach it", e)
		}
	}
	if _, ok := Find("chart", "stats"); ok {
		t.Error("chart.stats is internal")
	}
	if _, ok := Find("nope", "latest"); ok {
		t.Error("unknown service")
	}
}

func TestSubjectIsBuiltOnlyFromValidParts(t *testing.T) {
	if s, err := Subject("currency", "symbol"); err != nil || s != "svc.v1.currency.symbol" {
		t.Fatalf("%q %v", s, err)
	}
	if s, err := Subject("weather", "air-quality"); err != nil || s != "svc.v1.weather.air-quality" {
		t.Fatalf("%q %v", s, err)
	}
	for _, bad := range [][2]string{
		{"currency.symbol", "x"}, {"currency", "symbol.x"}, {"*", "symbol"}, {"currency", ">"}, {"currency", "a b"},
		{"", "x"}, {"currency", ""}, {"Currency", "x"}, {"currency", "x\n"}, {"..", "x"}, {"a", strings.Repeat("a", 40)},
		{"cur_rency", "x"},
	} {
		if s, err := Subject(bad[0], bad[1]); err == nil {
			t.Errorf("Subject(%q,%q) = %q, want an error", bad[0], bad[1], s)
		}
	}
}

func req(t *testing.T, svc, ep string, q string, body string) (map[string]any, error) {
	t.Helper()
	e, ok := Find(svc, ep)
	if !ok {
		t.Fatalf("no %s.%s", svc, ep)
	}
	vals, _ := url.ParseQuery(q)
	out, err := BuildRequest(e, vals, []byte(body))
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if out != nil {
		if err := json.Unmarshal(out, &m); err != nil {
			t.Fatal(err)
		}
	}
	return m, nil
}

func TestBuildRequestTypesQueryValuesFromTheDocs(t *testing.T) {
	m, err := req(t, "news", "latest", "limit=5&has_content=true&language=fa", "")
	if err != nil {
		t.Fatal(err)
	}
	if m["limit"] != float64(5) || m["has_content"] != true || m["language"] != "fa" {
		t.Fatalf("%v", m)
	}
	m, err = req(t, "weather", "current", "lat=35.7&lon=51.4", "")
	if err != nil || m["lat"] != 35.7 || m["lon"] != 51.4 {
		t.Fatalf("%v %v", m, err)
	}
	m, err = req(t, "movies", "item", "id=550", "")
	if err != nil || m["id"] != float64(550) {
		t.Fatalf("%v %v", m, err)
	}
	if m, err = req(t, "jokes", "categories", "", ""); err != nil || m != nil {
		t.Fatalf("no params should be an empty request: %v %v", m, err)
	}
}

func TestBuildRequestRefusals(t *testing.T) {
	cases := []struct{ name, svc, ep, q, body string }{
		{"missing required", "currency", "symbol", "", ""},
		{"blank required", "currency", "symbol", "symbol=+", ""},
		{"unknown query param", "currency", "symbol", "symbol=usd&evil=1", ""},
		{"unknown body param", "currency", "symbol", "", `{"symbol":"usd","evil":1}`},
		{"bad integer", "news", "latest", "limit=abc", ""},
		{"bad number", "weather", "current", "lat=north", ""},
		{"bad bool", "news", "latest", "has_content=maybe", ""},
		{"array in query", "translation", "translate", "texts=a,b&target=fa", ""},
		{"body not an object", "currency", "symbol", "", `["usd"]`},
		{"body trailing junk", "currency", "symbol", "", `{"symbol":"usd"} {}`},
		{"body not json", "currency", "symbol", "", `symbol=usd`},
		{"wrong type in body", "news", "latest", "", `{"limit":{"a":1}}`},
		{"array wrong type", "translation", "translate", "", `{"texts":"a","target":"fa"}`},
		{"huge value", "currency", "symbol", "symbol=" + strings.Repeat("a", 3000), ""},
	}
	for _, c := range cases {
		_, err := req(t, c.svc, c.ep, c.q, c.body)
		if err == nil {
			t.Errorf("%s: accepted", c.name)
		} else if _, ok := err.(*RequestError); !ok {
			t.Errorf("%s: %T, want *RequestError", c.name, err)
		}
	}
}

func TestBuildRequestBodyWinsOverQuery(t *testing.T) {
	m, err := req(t, "currency", "symbol", "symbol=eur", `{"symbol":"usd","currency":"IRT"}`)
	if err != nil || m["symbol"] != "usd" || m["currency"] != "IRT" {
		t.Fatalf("%v %v", m, err)
	}
	m, err = req(t, "translation", "translate", "", `{"texts":["a","b"],"target":"fa"}`)
	if err != nil || len(m["texts"].([]any)) != 2 {
		t.Fatalf("%v %v", m, err)
	}
}

func TestDocEndpointsNeverHaveNilLists(t *testing.T) {
	// currency.symbols documents no parameters; its catalogue Params is nil.
	raw, ok := Doc("currency")
	if !ok || len(raw.Endpoints) == 0 || raw.Endpoints[0].Name != "symbols" {
		t.Fatalf("catalogue changed: %+v", raw)
	}
	if raw.Endpoints[0].Params != nil {
		t.Fatalf("this test relies on the catalogue holding nil Params for currency.symbols")
	}
	eps, ok := DocEndpoints("currency")
	if !ok {
		t.Fatal("currency is not documented")
	}
	for _, e := range eps {
		if e.Params == nil || e.Errors == nil {
			t.Errorf("%s.%s: nil list after normalising", e.Service, e.Name)
		}
	}
	if got := eps[0].Params; len(got) != 0 {
		t.Errorf("symbols: %d params, want 0", len(got))
	}
	// The catalogue stays as it was: the copy is what changed.
	if after, _ := Doc("currency"); after.Endpoints[0].Params != nil {
		t.Fatal("the shared catalogue was mutated")
	}
	// Every documented service normalises cleanly, and the result is JSON-safe.
	for _, s := range Catalogue() {
		eps, ok := DocEndpoints(s.Name)
		if !ok || len(eps) != len(s.Endpoints) {
			t.Fatalf("%s: %d endpoints, want %d", s.Name, len(eps), len(s.Endpoints))
		}
		for _, e := range eps {
			if e.Params == nil || e.Errors == nil {
				t.Errorf("%s.%s: nil list", s.Name, e.Name)
			}
			b, err := json.Marshal(e)
			if err != nil {
				t.Fatalf("%s.%s: %v", s.Name, e.Name, err)
			}
			if !json.Valid(b) {
				t.Fatalf("%s.%s: invalid JSON", s.Name, e.Name)
			}
		}
	}
	if _, ok := DocEndpoints("nope"); ok {
		t.Error("an undocumented service is not documented")
	}
}

func TestNonNilTurnsNilIntoEmpty(t *testing.T) {
	if got := NonNil[string](nil); got == nil || len(got) != 0 {
		t.Errorf("NonNil(nil) = %#v", got)
	}
	in := []int{1}
	if got := NonNil(in); len(got) != 1 || &got[0] != &in[0] {
		t.Errorf("NonNil kept a different slice: %v", got)
	}
}
