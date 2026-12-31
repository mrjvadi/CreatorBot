package expirybackup

// Production Telegram sender wiring: adapts kit/tgfiles Bot API
// sendDocument to the DocumentSender seam. Destination chat/channel id
// is configured by the owner (numeric Telegram id as string).

import (
	"context"
	"fmt"
	"strconv"

	"github.com/mrjvadi/products/kit/tgfiles"
)

type tgfilesSender struct{ client *tgfiles.Client }

// TGFilesSender wraps a tgfiles client as a DocumentSender.
func TGFilesSender(c *tgfiles.Client) DocumentSender {
	if c == nil {
		return nil
	}
	return tgfilesSender{c}
}

func (s tgfilesSender) SendDocument(ctx context.Context, chatID, filename string, data []byte, caption string) error {
	chat, err := strconv.ParseInt(chatID, 10, 64)
	if err != nil {
		return fmt.Errorf("expirybackup: telegram destination %q is not a numeric chat/channel id", chatID)
	}
	_, err = s.client.SendDocument(ctx, chat, filename, data, caption)
	return err
}
