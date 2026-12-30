package botui

import (
	"context"
	"flag"
	"fmt"
	"os"
	"testing"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
	"github.com/mrjvadi/products/kit/botbuttons"

	"github.com/mrjvadi/creator/internal/lang"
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

// packaged is a backend that also sells packages.
type packaged struct{ *fakeBE }

func (packaged) PackageCatalog(context.Context) (creatorv1.PackageCatalog, error) {
	return creatorv1.PackageCatalog{Plans: []creatorv1.PackagePlan{{}}}, nil
}

func (packaged) Packages(context.Context, string) (creatorv1.PackageList, error) {
	return creatorv1.PackageList{}, nil
}

// The keyboards only a corner of the bot builds: what the other tests do not
// reach, built by the code that builds it.
func TestCornerButtons(t *testing.T) {
	h := newHarness(t)
	h.ui.be = packaged{h.be}
	h.press(alice, cbHome)
	h.press(alice, cbPackages)
	h.ui.walletBot = ""
	h.press(alice, cbWallet)
	h.press(alice, cbStatus+"nothing")

	free := creatorv1.Purchase{Kind: "renewal", State: "failed", Instance: anInstance, Free: true}
	_, failed := failedScreen(free)
	_, plan := productPage(h.be.cat.Products[0])
	one := botkit.NewKb().Screen("plan")
	if b, ok := idPrimary(buyLabel("x", h.be.cat.Products[0].Plans[1]), cbBuy, "plan-free"); ok {
		one.Row(b)
	}
	renew := botkit.NewKb().Screen("renew").Row(botkit.BtnSuccess(lang.T("btn.renew_free"), cbRenewOK+"t"))
	for _, kb := range []*botkit.Kb{failed, plan, one, renew, botsKb(),
		panelLinkKb("btn.login", "https://panel.example/a"), panelLinkKb("btn.enroll", "https://panel.example/b"),
		panelManageKb(botkit.URLBtn(lang.T("btn.manage"), "https://panel.example/c")), panelEnterKb("https://panel.example/d"),
		pbot.JoinKb([]pbotv1.GateItem{{Title: "کانال", URL: "https://t.me/x"}})} {
		if _, err := h.bot.Sender().Send(context.Background(), alice, "x", kb); err != nil {
			t.Fatal(err)
		}
	}
}
