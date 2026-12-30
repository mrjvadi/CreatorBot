package run

import (
	"testing"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

func TestTelegramOwner(t *testing.T) {
	if id, err := TelegramOwner("user:42"); err != nil || id != 42 {
		t.Fatal(id, err)
	}
	for _, bad := range []productv1.Owner{"", "org:5", "user:", "user:0", "user:abc", "42"} {
		if _, err := TelegramOwner(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestAnOwnerThatIsNotAUserIsAFinalUnsupportedExit(t *testing.T) {
	_, err := OwnerID(productv1.Instance{Owner: "org:5"})
	if Code(err) != productv1.ExitUnsupported {
		t.Fatalf("code %d from %v", Code(err), err)
	}
}

func TestAMissingBotTokenIsAFinalConfigurationError(t *testing.T) {
	for _, tok := range []string{"", "   "} {
		if _, err := (BotSettings{BotToken: tok}).Token(); Code(err) != productv1.ExitConfigInvalid {
			t.Errorf("%q: code %d", tok, Code(err))
		}
	}
	if tok, err := (BotSettings{BotToken: "1:a"}).Token(); err != nil || tok != "1:a" {
		t.Fatal(tok, err)
	}
}

func TestRequireEnvNamesTheMissingVariable(t *testing.T) {
	t.Setenv("KIT_RUN_TEST_VAR", "")
	_, err := RequireEnv("KIT_RUN_TEST_VAR")
	if Code(err) != productv1.ExitConfigInvalid || err == nil || !contains(err.Error(), "KIT_RUN_TEST_VAR") {
		t.Fatalf("%v", err)
	}
	t.Setenv("KIT_RUN_TEST_VAR", "x")
	if v, err := RequireEnv("KIT_RUN_TEST_VAR"); err != nil || v != "x" {
		t.Fatal(v, err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
