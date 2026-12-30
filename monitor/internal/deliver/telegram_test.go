package deliver_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/monitor/internal/deliver"
)

func TestTelegramSendsEditsAndGivesUpOnADeletedMessage(t *testing.T) {
	answer := `{"ok":true,"result":{"message_id":5}}`
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:])
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	client, err := tg.New("123456:test-token", tg.WithBase(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	m := deliver.Telegram{Sender: &botkit.Sender{API: client}}
	ctx := context.Background()
	id, err := m.Send(ctx, 1, "x", nil)
	if err != nil || id != 5 {
		t.Fatal(id, err)
	}
	if err := m.Edit(ctx, 1, id, "y", nil); err != nil {
		t.Fatal(err)
	}
	answer = `{"ok":false,"error_code":400,"description":"Bad Request: message to edit not found"}`
	if err := m.Edit(ctx, 1, id, "z", nil); !errors.Is(err, deliver.ErrGone) {
		t.Fatal(err)
	}
	answer = `{"ok":false,"error_code":400,"description":"Bad Request: message is not modified"}`
	if err := m.Edit(ctx, 1, id, "z", nil); err != nil {
		t.Fatal(err)
	}
	if strings.Join(asked, ",") != "sendMessage,editMessageText,editMessageText,editMessageText" {
		t.Fatal(asked)
	}
}
