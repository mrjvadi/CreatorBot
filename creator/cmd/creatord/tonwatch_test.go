package main

import (
	"strings"
	"testing"
	"time"
)

const (
	testnetAddr = "kQB9fIBqbj22Rm4Ii09yNPTy5uu6VRy4S2drZ6UB9NLUPIxm"
	rawAddr     = "0:7d7c806a6e3db6466e088b4f7234f4f2e6ebba551cb84b676b67a501f4d2d43c"
)

func setTon(t *testing.T, kv map[string]string) {
	for _, k := range []string{"TON_DEPOSIT_ADDRESS", "TON_NETWORK", "TON_API_BASE", "TON_API_KEY", "TON_POLL_INTERVAL", "TON_CONFIRM_AFTER", "TON_RECONCILE_INTERVAL", "TON_RECONCILE_BASE_TOLERANCE", "TON_RECONCILE_FEE_PER_DEPOSIT"} {
		t.Setenv(k, "")
	}
	for k, v := range kv {
		t.Setenv(k, v)
	}
}

func TestTonWatcherIsOffWithoutAnAddress(t *testing.T) {
	setTon(t, nil)
	c, err := loadTonConfig()
	if err != nil || c.Enabled() {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestTonDefaults(t *testing.T) {
	setTon(t, map[string]string{"TON_DEPOSIT_ADDRESS": rawAddr})
	c, err := loadTonConfig()
	if err != nil || !c.Enabled() {
		t.Fatal(err)
	}
	if c.APIBase != "https://toncenter.com/api/v3" || c.PollEvery != 15*time.Second || c.ConfirmAfter != 30*time.Second {
		t.Fatalf("%+v", c)
	}
	setTon(t, map[string]string{"TON_DEPOSIT_ADDRESS": testnetAddr, "TON_NETWORK": "testnet"})
	if c, err = loadTonConfig(); err != nil || c.APIBase != "https://testnet.toncenter.com/api/v3" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestTonConfigRefusesWrongNetworkAndBadValues(t *testing.T) {
	cases := map[string]map[string]string{
		"testnet address on mainnet": {"TON_DEPOSIT_ADDRESS": testnetAddr},
		"unknown network":            {"TON_DEPOSIT_ADDRESS": rawAddr, "TON_NETWORK": "devnet"},
		"bad address":                {"TON_DEPOSIT_ADDRESS": "EQnot-an-address"},
		"poll too fast":              {"TON_DEPOSIT_ADDRESS": rawAddr, "TON_POLL_INTERVAL": "100ms"},
		"api base not a url":         {"TON_DEPOSIT_ADDRESS": rawAddr, "TON_API_BASE": "toncenter.com"},
	}
	for name, kv := range cases {
		setTon(t, kv)
		if _, err := loadTonConfig(); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), testnetAddr) {
			t.Errorf("%s: error repeats the address", name)
		}
	}
}

func TestTonReconcilerDefaultsAndLimits(t *testing.T) {
	setTon(t, map[string]string{"TON_DEPOSIT_ADDRESS": rawAddr})
	c, err := loadTonConfig()
	if err != nil || c.ReconcileEvery != 10*time.Minute || c.ReconcileBase != 50_000_000 || c.ReconcileFee != 10_000_000 {
		t.Fatalf("%+v %v", c, err)
	}
	setTon(t, map[string]string{"TON_DEPOSIT_ADDRESS": rawAddr, "TON_RECONCILE_INTERVAL": "0"})
	if c, err := loadTonConfig(); err != nil || c.ReconcileEvery != 0 {
		t.Fatalf("0 must switch it off: %+v %v", c, err)
	}
	for _, bad := range []map[string]string{
		{"TON_RECONCILE_INTERVAL": "1s"}, {"TON_RECONCILE_INTERVAL": "soon"}, {"TON_RECONCILE_BASE_TOLERANCE": "-1"}, {"TON_RECONCILE_FEE_PER_DEPOSIT": "x"},
	} {
		bad["TON_DEPOSIT_ADDRESS"] = rawAddr
		setTon(t, bad)
		if _, err := loadTonConfig(); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
