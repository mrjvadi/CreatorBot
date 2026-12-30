package botui

import (
	"context"
	"flag"
	"fmt"
	"os"
	"testing"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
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

// The keyboards only a corner of the bot builds.
func TestCornerButtons(t *testing.T) {
	h := start(t)
	short := errorsv1.New(errorsv1.CodeFailedPrecondition, "x").WithReason("insufficient_funds")
	for screen, kb := range map[string]*botkit.Kb{
		"fail":          h.ui.failKb(short),
		pbot.ScreenJoin: pbot.JoinKb([]pbotv1.GateItem{{Title: "کانال", URL: "https://t.me/x"}}),
	} {
		recorder.Arrange(context.Background(), screen, kb.Markup().InlineKeyboard)
	}
}
