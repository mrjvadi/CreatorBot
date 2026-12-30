package forcejoin_test

import (
	"errors"
	"testing"

	"github.com/mrjvadi/products/kit/forcejoin"
	"github.com/mrjvadi/products/kit/pgstore"
)

func TestParseRef(t *testing.T) {
	for in, want := range map[string]string{"-1001234": "-1001234", "@mychan": "@mychan", "https://t.me/mychan/12": "@mychan",
		"t.me/my_chan?x=1": "@my_chan",
		" @MyChannel ":     "@MyChannel", "https://t.me/mychannel?x=1": "@mychannel"} { //nolint:gocritic // the spaces are the case
		if got, ok := forcejoin.ParseRef(in); !ok || got != want {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "0", "nonsense", "@ab", "@1abcdef", "https://t.me/+abcdef", "https://t.me/joinchat/x", "t.me/c/1/2", "mychannel", "@has space", "@bad-name"} {
		if got, ok := forcejoin.ParseRef(in); ok {
			t.Errorf("%q: accepted as %q", in, got)
		}
	}
}

func TestValidate(t *testing.T) {
	good := forcejoin.Lock{Kind: forcejoin.KindChat, Mode: forcejoin.Mandatory, ChatID: -1, URL: "https://t.me/a"}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*forcejoin.Lock){
		"no chat":        func(l *forcejoin.Lock) { l.ChatID = 0 },
		"script":         func(l *forcejoin.Lock) { l.URL = "javascript:x" },
		"negative cap":   func(l *forcejoin.Lock) { l.MemberCap = -1 },
		"request no url": func(l *forcejoin.Lock) { l.JoinRequest = true },
		"blocking link":  func(l *forcejoin.Lock) { l.Kind, l.ChatID = forcejoin.KindLink, 0 },
	} {
		l := good
		mutate(&l)
		if err := l.Validate(); !errors.Is(err, pgstore.ErrInvalid) {
			t.Error(name, err)
		}
	}
}

func TestProblemSentencesAndCap(t *testing.T) {
	link := forcejoin.Lock{Kind: forcejoin.KindLink, Mode: forcejoin.Optional, URL: "https://x.y"}
	for want, change := range map[string]func(*forcejoin.Lock){
		"":                                  func(*forcejoin.Lock) {},
		"a link lock has no chat":           func(l *forcejoin.Lock) { l.ChatID = 1 },
		"a link lock needs a link":          func(l *forcejoin.Lock) { l.URL = "" },
		"a link cannot have a member cap":   func(l *forcejoin.Lock) { l.MemberCap = 3 },
		`unknown lock kind "bot"`:           func(l *forcejoin.Lock) { l.Kind = "bot" },
		"the link must not contain spaces":  func(l *forcejoin.Lock) { l.URL = "https://x y" },
		"the member cap cannot be negative": func(l *forcejoin.Lock) { l.Kind, l.ChatID, l.MemberCap = forcejoin.KindChat, 1, -1 },
	} {
		l := link
		change(&l)
		if got := l.Problem(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	chat := forcejoin.Lock{Kind: forcejoin.KindChat, Mode: forcejoin.Mandatory, ChatID: -1, Active: true}
	off, optional := chat, chat
	off.Active, optional.Mode = false, forcejoin.Optional
	if !chat.Blocks() || off.Blocks() || optional.Blocks() {
		t.Error("only an active mandatory chat lock blocks")
	}
	if forcejoin.CapReached(0, 1000) || forcejoin.CapReached(5, 4) || !forcejoin.CapReached(5, 5) || !forcejoin.CapReached(5, 6) {
		t.Error("cap arithmetic")
	}
	if forcejoin.Progress(0, 3) != 0 || forcejoin.Progress(10, 5) != 0.5 || forcejoin.Progress(10, 99) != 1 {
		t.Error("progress")
	}
}
