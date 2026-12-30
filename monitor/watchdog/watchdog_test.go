// Package watchdog_test runs watchdog.sh with a fake docker, df and curl.
package watchdog_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const token = "123456:made-up-token"

// The fakes. The curl one writes its arguments and its stdin to two logs.
var fakes = map[string]string{
	"docker": `#!/bin/sh
[ -e "$FAKE/nodocker" ] && exit 1
[ "$1" = version ] && exit 0
eval "name=\${$#}"
[ -e "$FAKE/down-$name" ] && { echo "false false"; exit 0; }
echo "true false"
`,
	"df": `#!/bin/sh
free=50000000 used=40
[ -e "$FAKE/full" ] && free=1000000 used=97
printf 'Filesystem 1024-blocks Used Available Capacity Mounted\n/dev/x 100 100 %s %s%% /\n' "$free" "$used"
`,
	"curl": `#!/bin/sh
echo "$@" >>"$FAKE/args"
cat >>"$FAKE/stdin"
[ -e "$FAKE/offline" ] && exit 22
exit 0
`,
}

type rig struct {
	t         *testing.T
	dir, back string
	env       []string
}

func newRig(t *testing.T, env ...string) *rig {
	t.Helper()
	r := &rig{t: t, dir: t.TempDir(), back: t.TempDir()}
	for name, body := range fakes {
		if err := os.WriteFile(filepath.Join(r.dir, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	r.env = append([]string{
		"PATH=" + r.dir + ":/usr/bin:/bin", "FAKE=" + r.dir, "WATCHDOG_ENV=/nonexistent", "WATCHDOG_STATE_DIR=" + r.dir + "/state",
		"WATCHDOG_BACKUP_DIR=" + r.back, "WATCHDOG_BOT_TOKEN=" + token, "WATCHDOG_CHAT_ID=42", "WATCHDOG_LANG=en", "WATCHDOG_NAME=host",
	}, env...)
	r.backup("20261223T001700Z", time.Now())
	return r
}

func (r *rig) backup(name string, at time.Time) {
	r.t.Helper()
	p := filepath.Join(r.back, name)
	if err := os.MkdirAll(p, 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.Chtimes(p, at, at); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) set(flag string, on bool) {
	r.t.Helper()
	p := filepath.Join(r.dir, flag)
	if !on {
		_ = os.Remove(p)
		return
	}
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) read(name string) string {
	raw, _ := os.ReadFile(filepath.Join(r.dir, name))
	return string(raw)
}

// run runs the script once and returns the messages it sent in that run.
func (r *rig) run() []string {
	r.t.Helper()
	before := len(r.read("args"))
	cmd := exec.Command("bash", "watchdog.sh")
	cmd.Env = r.env
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("%v %s", err, out)
	}
	args := r.read("args")[before:]
	if strings.Contains(args, token) {
		r.t.Fatal("the token is on curl's command line")
	}
	var sent []string
	for _, line := range strings.Split(args, "\n") {
		if _, text, ok := strings.Cut(line, "text="); ok {
			sent = append(sent, text)
		}
	}
	return sent
}

func expect(t *testing.T, got []string, parts ...string) {
	t.Helper()
	if len(got) != len(parts) {
		t.Fatalf("%q, want %q", got, parts)
	}
	for i, p := range parts {
		if !strings.Contains(got[i], p) {
			t.Fatalf("%q lacks %q", got[i], p)
		}
	}
}

func TestADownContainerIsToldOnceAfterTwoRunsAndOnceWhenBack(t *testing.T) {
	r := newRig(t)
	expect(t, r.run())
	r.set("down-cb-nats", true)
	expect(t, r.run()) // one bad minute is a restart
	expect(t, r.run(), "cb-nats is not running")
	expect(t, r.run())
	r.set("down-cb-nats", false)
	expect(t, r.run(), "over: ")
	expect(t, r.run())
	if !strings.Contains(r.read("stdin"), "https://api.telegram.org/bot"+token+"/sendMessage") {
		t.Fatal(r.read("stdin"))
	}
}

func TestAMessageThatDidNotGoOutIsSentLater(t *testing.T) {
	r := newRig(t, "WATCHDOG_STRIKES=1")
	r.set("down-cb-paneld", true)
	r.set("offline", true)
	r.run()
	r.set("offline", false)
	expect(t, r.run(), "cb-paneld")
	expect(t, r.run())
}

func TestDockerDiskAndBackup(t *testing.T) {
	r := newRig(t, "WATCHDOG_STRIKES=1")
	r.set("nodocker", true)
	r.set("full", true)
	expect(t, r.run(), "Docker does not answer", "nearly full (976 MB free)")
	r.set("nodocker", false)
	r.set("full", false)
	expect(t, r.run(), "over: ", "over: ")

	if err := os.Remove(filepath.Join(r.back, "20261223T001700Z")); err != nil {
		t.Fatal(err)
	}
	// An hourly or unfinished one is not last night's backup.
	r.backup("hourly-20261223T090000Z", time.Now())
	r.backup("20261223T001700Z.partial", time.Now())
	r.backup("20261220T001700Z", time.Now().Add(-72*time.Hour))
	expect(t, r.run(), "no nightly backup in the last 26 hours")
	expect(t, r.run())
}

func TestSwitchedOffDoesNothingAndTheHeartbeatCarriesNothing(t *testing.T) {
	off := newRig(t, "WATCHDOG_OFF=1", "WATCHDOG_STRIKES=1", "HEARTBEAT_URL=https://beat.example/x")
	off.set("down-cb-nats", true)
	expect(t, off.run())
	if off.read("args") != "" {
		t.Fatal("curl ran while switched off")
	}

	r := newRig(t, "HEARTBEAT_URL=https://beat.example/x")
	expect(t, r.run())
	if strings.TrimSpace(r.read("args")) != "-fsS -m 10 -o /dev/null --config -" || r.read("stdin") != "url = \"https://beat.example/x\"\n" {
		t.Fatalf("%q %q", r.read("args"), r.read("stdin"))
	}
}

func TestSettingsComeFromTheFileAndItIsInPersianByDefault(t *testing.T) {
	r := newRig(t)
	file := filepath.Join(r.dir, "watchdog.env")
	body := "WATCHDOG_CONTAINERS=cb-only\nWATCHDOG_STRIKES=1\nWATCHDOG_LANG=fa\n"
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	r.env = append(r.env, "WATCHDOG_ENV="+file)
	r.set("down-cb-only", true)
	got := r.run()
	expect(t, got, "cb-only")
	if strings.Contains(got[0], "not running") {
		t.Fatal(got)
	}
}
