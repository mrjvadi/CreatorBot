package productv1

import (
	"crypto/ed25519"
	"encoding/hex"
	"strings"
	"testing"
)

// setEnv puts a complete, valid instance in the environment and returns a
// function to change one variable at a time.
func setEnv(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		EnvInstanceID:   "inst:buy_1",
		EnvProduct:      "prod_1",
		EnvVersion:      "1.0.0",
		EnvOwner:        "user:12345",
		EnvSubscription: "sub:buy_1",
		EnvDataDir:      "/data",
		EnvHealthAddr:   ":8080",
	} {
		t.Setenv(k, v)
	}
	// Cleared explicitly, so a test that says nothing about settings is not
	// quietly reading whatever the machine running the suite happens to have.
	t.Setenv(EnvSettings, "")
}

func TestACompleteEnvironmentIsRead(t *testing.T) {
	setEnv(t)
	t.Setenv(EnvSettings, `{"greeting":"hi","limit":5}`)

	i, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if i.InstanceID != "inst:buy_1" || i.Owner != "user:12345" || i.DataDir != "/data" {
		t.Fatalf("read back as %+v", i)
	}

	var settings struct {
		Greeting string `json:"greeting"`
		Limit    int    `json:"limit"`
	}
	if err := i.UnmarshalSettings(&settings); err != nil {
		t.Fatalf("settings: %v", err)
	}
	if settings.Greeting != "hi" || settings.Limit != 5 {
		t.Fatalf("settings came back as %+v", settings)
	}
}

func TestEveryMissingVariableIsReportedAtOnce(t *testing.T) {
	// A product that reports them one per restart takes six restarts to
	// configure, and each one looks like a different failure.
	setEnv(t)
	t.Setenv(EnvOwner, "")
	t.Setenv(EnvDataDir, "")
	t.Setenv(EnvHealthAddr, "")

	_, err := FromEnv()
	if err == nil {
		t.Fatal("an incomplete environment must be refused")
	}
	for _, want := range []string{EnvOwner, EnvDataDir, EnvHealthAddr} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not mention %s: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), EnvProduct) {
		t.Errorf("the error names a variable that was set: %v", err)
	}
}

func TestAProductWithNowhereToReportHealthIsRefused(t *testing.T) {
	// An instance nothing can ask about is indistinguishable from a hung one,
	// and the fleet's whole notion of health rests on being able to ask.
	setEnv(t)
	t.Setenv(EnvHealthAddr, "")
	if _, err := FromEnv(); err == nil {
		t.Fatal("an instance with no health address must be refused")
	}
}

func TestWhitespaceIsNotAValue(t *testing.T) {
	// A variable set to a space is the shape a broken template produces, and
	// it is worse than an unset one because it looks set.
	setEnv(t)
	t.Setenv(EnvInstanceID, "   ")
	if _, err := FromEnv(); err == nil {
		t.Fatal("a whitespace-only value must not count as set")
	}
}

func TestNoSettingsIsFine(t *testing.T) {
	// Most products have nothing for a renter to configure, and requiring an
	// empty object would make every one of them carry a `{}`.
	setEnv(t)
	i, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	var into struct{ Anything string }
	if err := i.UnmarshalSettings(&into); err != nil {
		t.Fatalf("absent settings must not be an error: %v", err)
	}
}

func TestSettingsThatDoNotParseAreRefusedAtStartup(t *testing.T) {
	// Not on the first request. A product that started anyway would turn a
	// configuration mistake into a customer-facing one.
	setEnv(t)
	t.Setenv(EnvSettings, `{"greeting": `)
	if _, err := FromEnv(); err == nil {
		t.Fatal("settings that are not JSON must be refused before starting")
	}
}

func TestAMisspelledSettingIsNotSilentlyIgnored(t *testing.T) {
	// The setting a renter thought they changed is usually the reason they are
	// looking at the screen at all.
	setEnv(t)
	t.Setenv(EnvSettings, `{"greting":"hi"}`)
	i, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Greeting string `json:"greeting"`
	}
	if err := i.UnmarshalSettings(&settings); err == nil {
		t.Fatal("an unknown setting must be reported, not defaulted away")
	}
}

func TestTheStartupLineCarriesNoSettings(t *testing.T) {
	// A renter's configuration routinely holds their own tokens, and a startup
	// line is the most-copied text in any incident (G-35).
	setEnv(t)
	t.Setenv(EnvSettings, `{"token":"7654321:AAH-super-secret"}`)
	i, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	line := i.Describe()
	if strings.Contains(line, "super-secret") || strings.Contains(line, "token") {
		t.Fatalf("the startup line leaked settings: %q", line)
	}
	for _, want := range []string{"prod_1", "1.0.0", "inst:buy_1", "sub:buy_1"} {
		if !strings.Contains(line, want) {
			t.Errorf("the startup line is missing %q: %q", want, line)
		}
	}
}

func TestTheFinalExitCodesAreDistinctFromTheRetryableOne(t *testing.T) {
	// This is the only reason these constants exist. Restarting a
	// misconfigured product forever burns a slot on the fleet and fills a log
	// with one line until somebody notices.
	seen := map[int]string{}
	for name, code := range map[string]int{
		"ok":          ExitOK,
		"failure":     ExitFailure,
		"config":      ExitConfigInvalid,
		"unsupported": ExitUnsupported,
	} {
		if other, ok := seen[code]; ok {
			t.Fatalf("%s and %s share exit code %d", name, other, code)
		}
		seen[code] = name
	}
	if ExitConfigInvalid == ExitFailure || ExitUnsupported == ExitFailure {
		t.Fatal("a final failure must be distinguishable from a retryable one")
	}
}

func TestOwnerIsCarriedWholeAndNotInterpreted(t *testing.T) {
	// A product that parsed this to find a telegram id would break the first
	// time a renter is something else.
	setEnv(t)
	t.Setenv(EnvOwner, "system:trial-pool")
	i, err := FromEnv()
	if err != nil {
		t.Fatalf("a non-user owner must be accepted: %v", err)
	}
	if i.Owner.String() != "system:trial-pool" {
		t.Fatalf("owner came back as %q", i.Owner)
	}
}

func TestTheLifecycleIsWrittenDownWhereAProductAuthorWillSeeIt(t *testing.T) {
	got := Lifecycle()
	for _, want := range []string{HealthPath, EnvDataDir, StopSignal, "ExitConfigInvalid"} {
		if !strings.Contains(got, want) {
			t.Errorf("the lifecycle does not mention %s", want)
		}
	}
}

func TestThePlatformKeyIsOptionalButNeverMangled(t *testing.T) {
	setEnv(t)
	i, err := FromEnv()
	if err != nil || i.PlatformKey != nil {
		t.Fatalf("no key is fine: %v %v", i.PlatformKey, err)
	}

	pub, _, _ := ed25519.GenerateKey(nil)
	t.Setenv(EnvPlatformKey, hex.EncodeToString(pub))
	i, err = FromEnv()
	if err != nil || !i.PlatformKey.Equal(pub) {
		t.Fatalf("a valid key must be read: %v", err)
	}

	// A verifier holding a mangled key rejects everything, and a product that
	// rejects every sponsored reply is quietly earning nothing.
	for _, bad := range []string{"zz", hex.EncodeToString(pub[:31]), hex.EncodeToString(append(pub, 0))} {
		t.Setenv(EnvPlatformKey, bad)
		if _, err := FromEnv(); err == nil {
			t.Errorf("key %q must be refused", bad)
		}
	}
}

func TestPlatformSlotsAndFree(t *testing.T) {
	base := map[string]string{
		EnvInstanceID: "i", EnvProduct: "p", EnvVersion: "v", EnvOwner: "user:1", EnvSubscription: "s",
		EnvDataDir: "/tmp", EnvHealthAddr: ":1",
	}
	set := func(extra map[string]string) {
		for k, v := range base {
			t.Setenv(k, v)
		}
		t.Setenv(EnvPlatformSlots, "")
		t.Setenv(EnvFree, "")
		for k, v := range extra {
			t.Setenv(k, v)
		}
	}
	set(nil)
	if i, err := FromEnv(); err != nil || i.PlatformSlots != 0 || i.Free {
		t.Fatalf("default: %+v %v", i, err)
	}
	set(map[string]string{EnvPlatformSlots: "2"})
	if i, _ := FromEnv(); i.PlatformSlots != 2 {
		t.Fatalf("two slots: %+v", i)
	}
	// Free always keeps one for the main sponsor.
	set(map[string]string{EnvFree: "1"})
	if i, _ := FromEnv(); !i.Free || i.PlatformSlots != 1 {
		t.Fatalf("free: %+v", i)
	}
	set(map[string]string{EnvFree: "1", EnvPlatformSlots: "3"})
	if i, _ := FromEnv(); i.PlatformSlots != 3 {
		t.Fatalf("free with three: %+v", i)
	}
	for _, bad := range []string{"x", "-1", "11"} {
		set(map[string]string{EnvPlatformSlots: bad})
		if _, err := FromEnv(); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}
