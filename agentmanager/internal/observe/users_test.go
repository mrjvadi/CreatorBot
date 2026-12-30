package observe

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
)

func TestUsersComeFromTheHealthReplyOrAreUnknown(t *testing.T) {
	bodies := map[string]string{
		"/inst-a": `{"status":"ok","users":0}`, "/inst-b": `{"status":"ok"}`,
		"/inst-c": `not json`, "/inst-d": `{"users":-1}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, bodies[r.URL.Path])
	}))
	defer srv.Close()
	o := New(Config{Users: HealthUsers(srv.Client(), func(name string) string { return srv.URL + "/" + name })})
	instance := func(name, state string) monitorv1.Container {
		return monitorv1.Container{Name: name, Kind: monitorv1.KindInstance, State: state}
	}
	cs := []monitorv1.Container{
		instance("inst-a", "running"), instance("inst-b", "running"), instance("inst-c", "running"),
		instance("inst-d", "running"), instance("inst-a", "exited"),
		{Name: "inst-a", Kind: monitorv1.KindPlatform, State: "running"},
	}
	o.countUsers(context.Background(), cs)
	if cs[0].Users == nil || *cs[0].Users != 0 {
		t.Fatalf("a real zero: %v", cs[0].Users)
	}
	for _, c := range cs[1:] {
		if c.Users != nil {
			t.Errorf("%s %s: %d", c.Name, c.State, *c.Users)
		}
	}
}
