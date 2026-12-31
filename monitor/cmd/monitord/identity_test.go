package main

import (
	"encoding/base64"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/identity"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// Fake per-service identities for this package's tests (LAW-SECCLOSE-01).
var testKeys, testSeeds = func() (map[string]*identity.Signer, map[string][]byte) {
	out := map[string]*identity.Signer{}
	seeds := map[string][]byte{}
	for _, id := range []string{"panel", "monitor", "monitord", "agent-s1", "nilops"} {
		sg, seed, _, err := identity.Generate(id)
		if err != nil {
			panic(err)
		}
		out[id], seeds[id] = sg, seed
	}
	return out, seeds
}()

func testRegistry() identity.Registry {
	raw := ""
	for id, sg := range testKeys {
		if raw != "" {
			raw += ","
		}
		raw += id + "=" + base64.StdEncoding.EncodeToString(sg.Public())
	}
	reg, err := identity.ParseRegistry(raw)
	if err != nil {
		panic(err)
	}
	return reg
}

func identityOption(id string) natsx.Option {
	if _, ok := testKeys[id]; !ok {
		sg, seed, _, err := identity.Generate(id)
		if err != nil {
			panic(err)
		}
		testKeys[id], testSeeds[id] = sg, seed
	}
	return natsx.WithIdentity(testKeys[id], testRegistry())
}

func identityEnv(id string) []string {
	_ = identityOption(id)
	return []string{
		"SERVICE_IDENTITY_ID=" + id,
		"SERVICE_SIGNING_KEY=" + base64.StdEncoding.EncodeToString(testSeeds[id]),
		"SERVICE_PUBLIC_KEYS=" + testRegistry().Format(),
	}
}

func setServiceIdentity(t *testing.T, id string) {
	t.Helper()
	for _, kv := range identityEnv(id) {
		for i := 0; i < len(kv); i++ {
			if kv[i] == '=' {
				t.Setenv(kv[:i], kv[i+1:])
				break
			}
		}
	}
}
