package bottext_test

import (
	"os/exec"
	"testing"
)

// The panel's drawing of a custom emoji is checked beside the editor round trip.
func TestThePanelDrawsCustomEmoji(t *testing.T) {
	out, err := exec.Command("node", "--test", "../../webkit/dev/bottext/art.test.mjs").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
