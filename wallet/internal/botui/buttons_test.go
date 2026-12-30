package botui

import (
	"flag"
	"fmt"
	"os"
	"testing"

	"github.com/mrjvadi/products/kit/botbuttons"
)

// recorder sees every keyboard the tests make the bot build.
var recorder *botbuttons.Recorder

// TestMain holds the declared buttons (Buttons) against the built ones: a new
// button that is not declared fails, and after a whole run so does a declared
// one no test builds.
func TestMain(m *testing.M) {
	var err error
	if recorder, err = botbuttons.NewRecorder(Buttons(), botbuttons.Options{}); err != nil {
		fmt.Println("the declared buttons are wrong:", err)
		os.Exit(1)
	}
	code := m.Run()
	problems := recorder.Undeclared()
	if f := flag.Lookup("test.run"); f.Value.String() == "" && code == 0 {
		problems = append(problems, recorder.Unbuilt()...)
	}
	for _, p := range problems {
		fmt.Println("buttons:", p)
		code = 1
	}
	os.Exit(code)
}

// The two buttons that only show in a corner: the list's way to itself while
// top-up is closed, and the first page from a later one.
func TestCornerButtons(t *testing.T) {
	everything := false // every switch off
	r := newRig(t, Config{Switches: switched(&everything), TopupAddress: testAddr})
	walkData(r)
	r.step(1, func() { r.press(alice, "tp:list") })
	r.step(1, func() { r.press(alice, "wl:5:2") })
}
