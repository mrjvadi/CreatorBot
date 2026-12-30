package botkit

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

type twoForms struct{}

func (twoForms) HTML() string { return "<b>plain</b>" }
func (twoForms) Rich() string { return "<h3>rich</h3>" }

func screenSender(t *testing.T, rich bool) (*fakeTG, *Sender) {
	t.Helper()
	f := newFake(t)
	return f, &Sender{API: f.cl, Rich: func() bool { return rich }}
}

func inline() *tg.InlineKeyboardMarkup {
	return &tg.InlineKeyboardMarkup{InlineKeyboard: [][]tg.InlineKeyboardButton{{{Text: "go", CallbackData: "g"}}}}
}

// refuse answers the first call of method with an error.
func (f *fakeTG) refuse(method string, code int, description string) {
	f.hook = func(m string, p map[string]any) (int, string) {
		if m != method || p["rich_message"] == nil {
			return 0, ""
		}
		return code, `{"ok":false,"error_code":` + strconv.Itoa(code) + `,"description":"` + description + `"}`
	}
}

func (f *fakeTG) methods() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		out = append(out, c.Method)
	}
	return strings.Join(out, " ")
}

func TestAScreenIsPlainUnlessRichIsOn(t *testing.T) {
	f, s := screenSender(t, false)
	ctx := context.Background()
	if _, err := s.SendScreen(ctx, 1, twoForms{}, inline()); err != nil {
		t.Fatal(err)
	}
	if err := s.EditOrSendScreen(ctx, 1, 9, twoForms{}, inline()); err != nil {
		t.Fatal(err)
	}
	if got := f.methods(); got != "sendMessage editMessageText" {
		t.Fatalf("calls = %s", got)
	}
	for _, c := range append(f.called("sendMessage"), f.called("editMessageText")...) {
		if c.Params["text"] != "<b>plain</b>" || c.Params["parse_mode"] != "HTML" || c.Params["rich_message"] != nil {
			t.Fatalf("%s %v", c.Method, c.Params)
		}
	}
	if (&Sender{API: f.cl}).richOn() {
		t.Fatal("a nil switch means never")
	}
}

func TestARichScreenIsRightToLeftAndKeepsItsButtons(t *testing.T) {
	f, s := screenSender(t, true)
	ctx := context.Background()
	if _, err := s.SendScreen(ctx, 1, twoForms{}, inline()); err != nil {
		t.Fatal(err)
	}
	if err := s.EditOrSendScreen(ctx, 1, 9, twoForms{}, inline()); err != nil {
		t.Fatal(err)
	}
	if got := f.methods(); got != "sendRichMessage editMessageText" {
		t.Fatalf("calls = %s", got)
	}
	for _, c := range append(f.called("sendRichMessage"), f.called("editMessageText")...) {
		rich, _ := c.Params["rich_message"].(map[string]any)
		if rich["html"] != "<h3>rich</h3>" || rich["is_rtl"] != true || c.Params["reply_markup"] == nil || c.Params["text"] != nil {
			t.Fatalf("%s %v", c.Method, c.Params)
		}
	}
}

func TestARefusedRichScreenFallsBackToThePlainOneOnce(t *testing.T) {
	for _, code := range []int{http.StatusBadRequest, http.StatusNotFound} {
		f, s := screenSender(t, true)
		f.refuse("sendRichMessage", code, "nope")
		if _, err := s.SendScreen(context.Background(), 1, twoForms{}, inline()); err != nil {
			t.Fatal(err)
		}
		if got := f.methods(); got != "sendRichMessage sendMessage" {
			t.Fatalf("%d: calls = %s", code, got)
		}
		if f.called("sendMessage")[0].Params["reply_markup"] == nil {
			t.Fatal("the plain form lost its buttons")
		}

		f, s = screenSender(t, true)
		f.refuse("editMessageText", code, "nope")
		if err := s.EditOrSendScreen(context.Background(), 1, 9, twoForms{}, inline()); err != nil {
			t.Fatal(err)
		}
		if got := f.methods(); got != "editMessageText editMessageText" {
			t.Fatalf("%d: calls = %s", code, got)
		}
		if f.called("editMessageText")[1].Params["text"] != "<b>plain</b>" {
			t.Fatal("the second edit is not the plain form")
		}
	}
}

func TestAnUnknownOutcomeNeverSendsTwice(t *testing.T) {
	for name, answer := range map[string]func(){
		"connection lost": func() { panic(http.ErrAbortHandler) },
		"server error":    nil,
	} {
		f, s := screenSender(t, true)
		f.hook = func(string, map[string]any) (int, string) {
			if answer != nil {
				answer()
			}
			return http.StatusBadGateway, `{"ok":false,"error_code":502,"description":"bad gateway"}`
		}
		if _, err := s.SendScreen(context.Background(), 1, twoForms{}, nil); err == nil {
			t.Fatalf("%s: no error", name)
		}
		if err := s.EditOrSendScreen(context.Background(), 1, 9, twoForms{}, nil); err == nil {
			t.Fatalf("%s: no error from the edit", name)
		}
		if got := f.methods(); got != "sendRichMessage editMessageText" {
			t.Fatalf("%s: calls = %s", name, got)
		}
	}
}

func TestAnUnchangedRichScreenIsSuccess(t *testing.T) {
	f, s := screenSender(t, true)
	f.refuse("editMessageText", http.StatusBadRequest, "Bad Request: message is not modified")
	if err := s.EditOrSendScreen(context.Background(), 1, 9, twoForms{}, inline()); err != nil {
		t.Fatal(err)
	}
	if got := f.methods(); got != "editMessageText" {
		t.Fatalf("calls = %s", got)
	}
}

func TestADeletedMessageIsSentAgain(t *testing.T) {
	f, s := screenSender(t, true)
	f.refuse("editMessageText", http.StatusBadRequest, "Bad Request: message to edit not found")
	if err := s.EditOrSendScreen(context.Background(), 1, 9, twoForms{}, inline()); err != nil {
		t.Fatal(err)
	}
	if got := f.methods(); got != "editMessageText sendRichMessage" {
		t.Fatalf("calls = %s", got)
	}
}

func TestAReplyKeyboardGoesAsANewMessage(t *testing.T) {
	f, s := screenSender(t, true)
	kb := &tg.ReplyKeyboardMarkup{Keyboard: [][]tg.KeyboardButton{{{Text: "a"}}}}
	if err := s.EditOrSendScreen(context.Background(), 1, 9, twoForms{}, kb); err != nil {
		t.Fatal(err)
	}
	if err := s.EditOrSendScreen(context.Background(), 1, 0, twoForms{}, (*tg.InlineKeyboardMarkup)(nil)); err != nil {
		t.Fatal(err)
	}
	if got := f.methods(); got != "sendRichMessage sendRichMessage" {
		t.Fatalf("calls = %s", got)
	}
	if f.called("sendRichMessage")[1].Params["reply_markup"] != nil {
		t.Fatal("a nil keyboard was sent")
	}
}
