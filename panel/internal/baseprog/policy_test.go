package baseprog

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/mrjvadi/platform-sdk-go/redisx"
)

type memSwitches struct {
	kv   map[string]string
	fail bool
}

func (m *memSwitches) Get(_ context.Context, k string) (string, error) {
	if m.fail {
		return "", errors.New("redis is away")
	}
	v, ok := m.kv[k]
	if !ok {
		return "", redisx.ErrNil
	}
	return v, nil
}

func (m *memSwitches) Set(_ context.Context, k, v string, _ time.Duration) error {
	if m.fail {
		return errors.New("redis is away")
	}
	m.kv[k] = v
	return nil
}

func newSwitches() *memSwitches { return &memSwitches{kv: map[string]string{}} }

func TestDefaultsKeepDocumentedServicesAsTheyWere(t *testing.T) {
	for name, want := range map[string]Access{"currency": {true, true}, "chart": {true, true}, "telegram": {true, false}} {
		if got, known := NewPolicy(newSwitches()).Read(ctx5(), name); got != want || !known {
			t.Errorf("%s = %+v %v, want %+v", name, got, known, want)
		}
		var none *Policy
		if got, _ := none.Read(ctx5(), name); got != want {
			t.Errorf("%s without a store = %+v", name, got)
		}
	}
}

func TestWhoMayUseAService(t *testing.T) {
	for _, c := range []struct {
		access          Access
		admin, customer bool
	}{
		{Access{false, false}, false, false},
		{Access{true, false}, true, false},
		{Access{false, true}, true, true},
		{Access{true, true}, true, true},
	} {
		p := NewPolicy(newSwitches())
		if err := p.Save(ctx5(), "currency", c.access); err != nil {
			t.Fatal(err)
		}
		if p.Allows(ctx5(), "currency", true) != c.admin || p.Allows(ctx5(), "currency", false) != c.customer {
			t.Errorf("%+v: admin %v customer %v", c.access, p.Allows(ctx5(), "currency", true), p.Allows(ctx5(), "currency", false))
		}
	}
}

func TestAStoreThatCannotBeReadNeverOpensAService(t *testing.T) {
	db := newSwitches()
	p := NewPolicy(db)
	now := time.Unix(1_800_000_000, 0)
	p.now = func() time.Time { return now }
	if err := p.Save(ctx5(), "currency", Access{Private: true}); err != nil {
		t.Fatal(err)
	}
	db.fail = true
	now = now.Add(time.Hour)
	if got, known := p.Read(ctx5(), "currency"); got != (Access{Private: true}) || !known {
		t.Fatalf("the last known value: %+v %v", got, known)
	}
	if got, known := p.Read(ctx5(), "news"); got != (Access{}) || known {
		t.Fatalf("nothing known: %+v %v", got, known)
	}
	if p.Save(ctx5(), "news", Access{Public: true}) == nil || p.Allows(ctx5(), "news", false) {
		t.Fatal("a failed save must not take effect")
	}
}

// Another replica's change is seen once the short cache has run out.
func TestSwitchesAreReadAgainAfterTheCache(t *testing.T) {
	db := newSwitches()
	p := NewPolicy(db)
	now := time.Unix(1_800_000_000, 0)
	p.now = func() time.Time { return now }
	p.Read(ctx5(), "news")
	if err := NewPolicy(db).Save(ctx5(), "news", Access{}); err != nil {
		t.Fatal(err)
	}
	if !p.Allows(ctx5(), "news", false) {
		t.Fatal("cached")
	}
	now = now.Add(accessTTL + time.Second)
	if p.Allows(ctx5(), "news", false) {
		t.Fatal("the change was never read")
	}
}

func TestASwitchedOffServiceGivesBotsNothingNotEvenFromTheCache(t *testing.T) {
	b := newBus()
	r := newResolver(b, &memKeys{}, nil)
	r.UseStore(newSwitches())
	keys := []string{"news.latest", "currency.usd", "nosuch.key"}
	if got := r.Resolve(ctx5(), keys); got.Values["news.latest"] == "" {
		t.Fatalf("%+v", got)
	}
	for _, service := range []string{"news", "currency"} {
		if err := r.Policy().Save(ctx5(), service, Access{Private: true}); err != nil {
			t.Fatal(err)
		}
	}
	calls := len(b.subjects())
	got := r.Resolve(ctx5(), keys)
	if len(got.Values) != 0 || strings.Join(got.Unavailable, ",") != "currency.usd,news.latest" || strings.Join(got.Unknown, ",") != "nosuch.key" {
		t.Fatalf("%+v", got)
	}
	if len(b.subjects()) != calls {
		t.Fatalf("asked upstream: %v", b.subjects()[calls:])
	}
	if v := r.Preview(ctx5(), []string{"news.latest"}, false)["news.latest"]; v != nil {
		t.Fatalf("a customer's preview leaked %q", *v)
	}
	if r.Preview(ctx5(), []string{"news.latest"}, true)["news.latest"] == nil {
		t.Fatal("the admin keeps the preview of a private service")
	}
}

func TestEveryProbeIsADocumentedCallThatReadsOnly(t *testing.T) {
	var checked, not []string
	for _, d := range Catalogue() {
		if d.Probe == nil {
			not = append(not, d.Name)
			continue
		}
		checked = append(checked, d.Name)
		ep, ok := Find(d.Name, d.Probe.Endpoint)
		if !ok || writeLike(d.Probe.Endpoint) || d.Probe.Want == "" {
			t.Fatalf("%s: %+v", d.Name, d.Probe)
		}
		query := url.Values{}
		var body []byte
		if len(d.Probe.Params) > 0 {
			body, _ = json.Marshal(d.Probe.Params)
		}
		if _, err := BuildRequest(ep, query, body); err != nil {
			t.Errorf("%s: %v", d.Name, err)
		}
	}
	// chart renders a picture and uploads it.
	if strings.Join(not, ",") != "chart" || len(checked) != 9 {
		t.Fatalf("checked %v, not %v", checked, not)
	}
}

func TestProbeSaysWhyAServiceCannotBeUsed(t *testing.T) {
	for name, c := range map[string]struct {
		service, reply, code, text, want string
	}{
		"good":           {service: "movies", reply: `{"movies":[{"title":"a"}]}`},
		"empty list":     {service: "movies", reply: `{"movies":[]}`, want: "پاسخ خالی بود"},
		"not configured": {service: "translation", code: "500", text: "translation provider is not configured", want: "پیکربندی نشده"},
		"refused":        {service: "translation", code: "400", text: "bad request: no such language", want: "نپذیرفت"},
		"broken":         {service: "news", code: "500", text: "mongo: secret", want: "نتوانست"},
		"silent":         {service: "news", want: "در دسترس نیست"},
	} {
		b := newBus()
		b.handler = func(string, []byte) (*nats.Msg, error) {
			switch {
			case c.code != "":
				return errMsg(c.code, c.text), nil
			case c.reply != "":
				return okMsg(c.reply), nil
			}
			return nil, nats.ErrNoResponders
		}
		d, _ := Doc(c.service)
		got := RunProbe(ctx5(), NewGateway(b, nil), d, time.Unix(1_800_000_000, 0))
		if got.OK != (c.want == "") || !strings.Contains(got.Reason, c.want) || strings.Contains(got.Reason, "secret") {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestWhyAServiceCannotBeSwitchedOn(t *testing.T) {
	ok := Facts{Documented: true, Discovery: true, Instances: 1}
	for name, c := range map[string]struct {
		facts           Facts
		private, public string
	}{
		"fine":         {ok, "", ""},
		"no discovery": {Facts{Documented: true}, "در دسترس نیست", "در دسترس نیست"},
		"silent":       {Facts{Documented: true, Discovery: true}, "گزارش نمی‌دهد", "گزارش نمی‌دهد"},
		"failed check": {Facts{Documented: true, Discovery: true, Instances: 1, Check: &Check{Reason: "خالی"}}, "خالی", "خالی"},
		"undocumented": {Facts{Discovery: true, Instances: 1}, "", "مستندی ندارد"},
	} {
		private, public := c.facts.Blocked(), c.facts.PublicBlocked()
		if (private == "") != (c.private == "") || !strings.Contains(private, c.private) || (public == "") != (c.public == "") || !strings.Contains(public, c.public) {
			t.Errorf("%s: %q / %q", name, private, public)
		}
	}
}

func TestEveryReasonHasWords(t *testing.T) {
	for key, text := range words {
		if text == "" || Text(key) == "" {
			t.Errorf("%s is empty", key)
		}
	}
	if got := Text("check_failed", "reason", "x"); strings.Contains(got, "{") || !strings.HasSuffix(got, "x") {
		t.Fatal(got)
	}
}
