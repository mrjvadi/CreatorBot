package productv1

import (
	"strings"
	"testing"
	"time"
)

func TestIsMigrateIsExactlyOneArgument(t *testing.T) {
	if !IsMigrate([]string{"migrate"}) {
		t.Error("the migrate argument was not recognised")
	}
	for _, args := range [][]string{nil, {}, {"migrate", "--force"}, {"Migrate"}, {"serve"}, {"", "migrate"}} {
		if IsMigrate(args) {
			t.Errorf("%q selected migrate mode", args)
		}
	}
}

func setMigrateEnv(t *testing.T) {
	t.Helper()
	t.Setenv(EnvJob, MigrateArg)
	t.Setenv(EnvProduct, "uploader")
	t.Setenv(EnvVersion, "1.4.0")
	t.Setenv(EnvMigrateDSN, "postgres://owner:secret@db/uploader")
	t.Setenv(EnvMigrateLockTimeout, "")
}

func TestMigrateFromEnv(t *testing.T) {
	setMigrateEnv(t)
	c, err := MigrateFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if c.Product != "uploader" || c.Version != "1.4.0" || c.LockTimeout != DefaultMigrateLockTimeout {
		t.Fatalf("read back as %+v", c)
	}
	if strings.Contains(c.String(), "secret") || strings.Contains(c.String(), "postgres://") {
		t.Errorf("the description leaks the credential: %s", c)
	}

	t.Setenv(EnvMigrateLockTimeout, "45s")
	if c, err = MigrateFromEnv(); err != nil || c.LockTimeout != 45*time.Second {
		t.Errorf("lock timeout: %v %v", c.LockTimeout, err)
	}
}

func TestMigrateFromEnvRefusesWhatIsNotAMigrateJob(t *testing.T) {
	for name, mut := range map[string]func(*testing.T){
		"not a job":    func(t *testing.T) { t.Setenv(EnvJob, "") },
		"another job":  func(t *testing.T) { t.Setenv(EnvJob, "backup") },
		"no dsn":       func(t *testing.T) { t.Setenv(EnvMigrateDSN, " ") },
		"no product":   func(t *testing.T) { t.Setenv(EnvProduct, "") },
		"no version":   func(t *testing.T) { t.Setenv(EnvVersion, "") },
		"bad timeout":  func(t *testing.T) { t.Setenv(EnvMigrateLockTimeout, "soon") },
		"tiny timeout": func(t *testing.T) { t.Setenv(EnvMigrateLockTimeout, "10ms") },
		"huge timeout": func(t *testing.T) { t.Setenv(EnvMigrateLockTimeout, "24h") },
	} {
		setMigrateEnv(t)
		mut(t)
		if _, err := MigrateFromEnv(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAnInstanceEnvironmentIsNotAMigrateJob(t *testing.T) {
	// FromEnv's environment has no PRODUCT_JOB: a running bot cannot be
	// mistaken for a job, and a job (no instance id) cannot pass FromEnv.
	setEnv(t)
	t.Setenv(EnvMigrateDSN, "postgres://owner@db/x")
	if _, err := MigrateFromEnv(); err == nil {
		t.Error("an instance environment was accepted as a migrate job")
	}
	t.Setenv(EnvInstanceID, "")
	if _, err := FromEnv(); err == nil {
		t.Error("an environment with no instance id was accepted as an instance")
	}
}

func TestMigrateLockKey(t *testing.T) {
	if MigrateLockKey("uploader") != MigrateLockKey("uploader") {
		t.Fatal("the key is not stable")
	}
	if MigrateLockKey("uploader") == MigrateLockKey("vpn") {
		t.Error("two products share a lock")
	}
	for _, p := range []string{"uploader", "vpn", "", "x"} {
		if MigrateLockKey(p) < 0 {
			t.Errorf("%q: negative key", p)
		}
	}
	// Pinned: every image of every version must compute the same number, or
	// two runners would stop excluding each other.
	if got := MigrateLockKey("uploader"); got != 7436803436490241795 {
		t.Errorf("the uploader lock key changed to %d; every runner of every version must agree", got)
	}
}

func TestMigrateExitCodesDoNotCollide(t *testing.T) {
	codes := map[int]string{ExitOK: "ok", ExitFailure: "failure", ExitConfigInvalid: "config", ExitUnsupported: "unsupported", ExitMigrateBusy: "busy"}
	if len(codes) != 5 {
		t.Error("two exit codes are the same number")
	}
}
