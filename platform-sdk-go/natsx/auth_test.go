package natsx_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nats-io/nkeys"

	"github.com/mrjvadi/platform-sdk-go/natsx"
)

func clearAuthEnv(t *testing.T) {
	t.Helper()
	t.Setenv(natsx.EnvNKeySeed, "")
	t.Setenv(natsx.EnvNKeySeedFile, "")
	t.Setenv(natsx.EnvInboxPrefix, "")
}

func newSeed(t *testing.T) string {
	t.Helper()
	kp, err := nkeys.CreateUser()
	if err != nil {
		t.Fatal(err)
	}
	seed, err := kp.Seed()
	if err != nil {
		t.Fatal(err)
	}
	return string(seed)
}

func TestNoAuthEnvironmentMeansNoAuthOptions(t *testing.T) {
	clearAuthEnv(t)
	opts, err := natsx.AuthFromEnv()
	if err != nil || len(opts) != 0 {
		t.Fatalf("opts=%d err=%v", len(opts), err)
	}
}

func TestASeedAndAPrefixEachAddAnOption(t *testing.T) {
	clearAuthEnv(t)
	t.Setenv(natsx.EnvNKeySeed, newSeed(t))
	t.Setenv(natsx.EnvInboxPrefix, "_INBOX.creator")
	opts, err := natsx.AuthFromEnv()
	if err != nil || len(opts) != 2 {
		t.Fatalf("opts=%d err=%v", len(opts), err)
	}
}

func TestASeedFileIsRead(t *testing.T) {
	clearAuthEnv(t)
	path := filepath.Join(t.TempDir(), "role.seed")
	if err := os.WriteFile(path, []byte(newSeed(t)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(natsx.EnvNKeySeedFile, path)
	opts, err := natsx.AuthFromEnv()
	if err != nil || len(opts) != 1 {
		t.Fatalf("opts=%d err=%v", len(opts), err)
	}
}

func TestBothSeedSourcesTogetherAreRefused(t *testing.T) {
	clearAuthEnv(t)
	t.Setenv(natsx.EnvNKeySeed, newSeed(t))
	t.Setenv(natsx.EnvNKeySeedFile, "/nonexistent")
	if _, err := natsx.AuthFromEnv(); err == nil {
		t.Fatal("two seed sources were accepted")
	}
}

func TestAMalformedSeedIsRefusedWithoutEchoingIt(t *testing.T) {
	clearAuthEnv(t)
	bad := "SUAnotAValidSeedButLongEnoughToLookLikeOne"
	t.Setenv(natsx.EnvNKeySeed, bad)
	_, err := natsx.AuthFromEnv()
	if err == nil {
		t.Fatal("malformed seed accepted")
	}
	if strings.Contains(err.Error(), bad) {
		t.Fatalf("error leaks the seed: %v", err)
	}
}

func TestAnAccountSeedIsNotAUserSeed(t *testing.T) {
	clearAuthEnv(t)
	kp, _ := nkeys.CreateAccount()
	seed, _ := kp.Seed()
	t.Setenv(natsx.EnvNKeySeed, string(seed))
	if _, err := natsx.AuthFromEnv(); err == nil {
		t.Fatal("a non-user seed was accepted")
	}
}

func TestInboxPrefixMustBeALiteralUnderInbox(t *testing.T) {
	for _, bad := range []string{"creator", "_INBOX.", "_INBOX.a.*", "_INBOX.a.>", "_INBOX.a b", "_INBOX.a.", "_INBOX..a", "INBOX.a"} {
		clearAuthEnv(t)
		t.Setenv(natsx.EnvInboxPrefix, bad)
		if _, err := natsx.AuthFromEnv(); err == nil {
			t.Errorf("prefix %q was accepted", bad)
		}
	}
}

func TestConnectFailsBeforeDialingOnABadSeed(t *testing.T) {
	clearAuthEnv(t)
	t.Setenv(natsx.EnvNKeySeed, "garbage")
	// The address is unreachable on purpose: the error must be about the seed,
	// proving the service never gets as far as the network.
	_, err := natsx.Connect("nats://127.0.0.1:1", "t", quiet(), natsx.WithEnvAuth())
	if err == nil || !strings.Contains(err.Error(), "seed") {
		t.Fatalf("err=%v", err)
	}
	if !errors.Is(err, natsx.ErrAuthConfig) {
		t.Fatalf("a bad seed must be marked ErrAuthConfig so a caller can stop for good: %v", err)
	}
}

func TestAnUnreachableServerIsNotAnAuthConfigError(t *testing.T) {
	// Retrying is right for this one; treating it as final would turn a
	// network blip into an instance that never comes back.
	clearAuthEnv(t)
	_, err := natsx.Connect("nats://127.0.0.1:1", "t", quiet(), natsx.WithEnvAuth())
	if err == nil {
		t.Skip("something is listening on 127.0.0.1:1")
	}
	if errors.Is(err, natsx.ErrAuthConfig) {
		t.Fatalf("an unreachable server was reported as an auth config error: %v", err)
	}
}
