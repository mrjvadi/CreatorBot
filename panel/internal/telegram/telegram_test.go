package telegram

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const good = "123456:ABCDEFghijklmnopqrstuvwxyz0123456789_-"

func TestGetMe(t *testing.T) {
	var seen string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.URL.Path
		switch {
		case strings.HasPrefix(r.URL.Path, "/bot"+good+"/"):
			w.Write([]byte(`{"ok":true,"result":{"id":123456,"is_bot":true,"first_name":"My Files","username":"myfilesbot"}}`))
		default:
			w.WriteHeader(401)
			w.Write([]byte(`{"ok":false,"error_code":401,"description":"Unauthorized"}`))
		}
	}))
	defer srv.Close()
	c := New(srv.URL)

	me, err := c.GetMe(context.Background(), " "+good+"\n")
	if err != nil || me.Username != "myfilesbot" || me.ID != 123456 || me.Title != "My Files" {
		t.Fatalf("%+v %v", me, err)
	}
	if seen != "/bot"+good+"/getMe" {
		t.Fatal(seen)
	}

	var bad ErrBadToken
	if _, err := c.GetMe(context.Background(), "123456:"+strings.Repeat("x", 35)); !errors.As(err, &bad) {
		t.Fatalf("want ErrBadToken, got %v", err)
	}
	if _, err := c.GetMe(context.Background(), "not a token"); !errors.As(err, &bad) {
		t.Fatalf("shape not checked: %v", err)
	}
	if seen != "/bot123456:"+strings.Repeat("x", 35)+"/getMe" {
		t.Fatal("a malformed token went over the network")
	}
}
