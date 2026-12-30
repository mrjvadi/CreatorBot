package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTransfersAreServedInOrderAndFiltered(t *testing.T) {
	s := &server{deposit: "0:" + strings.Repeat("11", 32)}
	srv := httptest.NewServer(s.mux())
	defer srv.Close()

	post := func(body string) map[string]any {
		resp, err := srv.Client().Post(srv.URL+"/_admin/transfer", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return m
	}
	a := post(`{"value":"5","comment":"TP-x"}`)
	b := post(`{"value":"6","bounced":true}`)
	if a["lt"].(float64) >= b["lt"].(float64) {
		t.Fatal("lt must rise")
	}
	get := func(q string) []any {
		resp, err := srv.Client().Get(srv.URL + "/api/v3/transactions?" + q)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m struct{ Transactions []any }
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return m.Transactions
	}
	if n := len(get("account=0:" + strings.Repeat("11", 32))); n != 2 {
		t.Fatalf("got %d", n)
	}
	if n := len(get("account=0:" + strings.Repeat("22", 32))); n != 0 {
		t.Fatalf("another account got %d", n)
	}
	if n := len(get("account=0:" + strings.Repeat("11", 32) + "&start_lt=" + strings.TrimSuffix(strings.Split(jsonNum(b["lt"]), ".")[0], "e+15"))); n != 1 {
		t.Fatalf("start_lt got %d", n)
	}
	if resp, _ := srv.Client().Post(srv.URL+"/_admin/transfer", "application/json", strings.NewReader(`{"value":"x"}`)); resp.StatusCode != 400 {
		t.Fatal("bad value accepted")
	}
}

func jsonNum(v any) string { b, _ := json.Marshal(int64(v.(float64))); return string(b) }

func TestBalanceIsTheTransfersLessFeesAndCanBeForced(t *testing.T) {
	dep := "0:" + strings.Repeat("11", 32)
	s := &server{deposit: dep, fee: 10}
	srv := httptest.NewServer(s.mux())
	defer srv.Close()
	post := func(path, body string) int {
		resp, err := srv.Client().Post(srv.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	bal := func(addr string) (string, any) {
		resp, err := srv.Client().Get(srv.URL + "/api/v3/addressInformation?address=" + addr)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return m["balance"].(string), m["last_transaction_lt"]
	}
	if b, lt := bal(dep); b != "0" || lt != nil {
		t.Fatalf("empty: %s %v", b, lt)
	}
	post("/_admin/transfer", `{"value":"1000","comment":"x"}`)
	post("/_admin/transfer", `{"value":"500"}`)
	if b, lt := bal(dep); b != "1480" || lt == nil {
		t.Fatalf("after two transfers: %s %v", b, lt)
	}
	if b, _ := bal("0:" + strings.Repeat("22", 32)); b != "0" {
		t.Fatalf("another account: %s", b)
	}
	if post("/_admin/balance", `{"balance":"7"}`) != 200 {
		t.Fatal("set refused")
	}
	if b, _ := bal(dep); b != "7" {
		t.Fatalf("forced: %s", b)
	}
	post("/_admin/transfer", `{"value":"100"}`) // arrives on top of the forced figure
	if b, _ := bal(dep); b != "97" {
		t.Fatalf("after another transfer: %s", b)
	}
	post("/_admin/balance", `{"reset":true}`)
	if b, _ := bal(dep); b != "1570" {
		t.Fatalf("reset: %s", b)
	}
	if post("/_admin/balance", `{"balance":"-1"}`) != 400 {
		t.Fatal("negative balance accepted")
	}
}
