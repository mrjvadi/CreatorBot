package tg

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"strconv"
)

// MessageGenerationStopped is the user stopping a streamed draft.
type MessageGenerationStopped struct {
	Chat            Chat  `json:"chat"`
	MessageThreadID int64 `json:"message_thread_id,omitempty"`
	DraftID         int64 `json:"draft_id"`
}

// SendMessageDraft shows a temporary preview of a message being written in a
// private chat (https://core.telegram.org/bots/api#sendmessagedraft). It is
// plain text, lasts 30 seconds and is replaced by the next draft with the same
// non-zero draftID; the finished answer is sent with SendMessage. With canStop
// the user gets a stop button, reported as stopped_message_generation.
func (c *Client) SendMessageDraft(ctx context.Context, chatID, draftID int64, text string, canStop bool) error {
	params := map[string]any{"chat_id": chatID, "draft_id": draftID, "text": text}
	if canStop {
		params["can_stop"] = true
	}
	return c.call(ctx, "sendMessageDraft", params, nil)
}

// SendChatAction shows "typing", "upload_photo" and the like for up to five
// seconds.
func (c *Client) SendChatAction(ctx context.Context, chatID int64, action string) error {
	return c.call(ctx, "sendChatAction", map[string]any{"chat_id": chatID, "action": action}, nil)
}

// SendPhotoBytes uploads a picture (at most 10 MB) with an HTML caption. The
// request is multipart, so a Middleware does not see it.
func (c *Client) SendPhotoBytes(ctx context.Context, chatID int64, name string, data []byte, caption string) (Message, error) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	fields := map[string]string{"chat_id": strconv.FormatInt(chatID, 10)}
	if caption != "" {
		fields["caption"], fields["parse_mode"] = caption, "HTML"
	}
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			return Message{}, fmt.Errorf("tg: sendPhoto: encode: %w", err)
		}
	}
	part, err := w.CreateFormFile("photo", name)
	if err == nil {
		_, err = part.Write(data)
	}
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		return Message{}, fmt.Errorf("tg: sendPhoto: encode: %w", err)
	}
	raw, err := c.postBody(ctx, "sendPhoto", w.FormDataContentType(), body.Bytes())
	if err != nil {
		return Message{}, err
	}
	var m Message
	if err := json.Unmarshal(raw, &m); err != nil {
		return Message{}, fmt.Errorf("tg: sendPhoto: decode result: %w", err)
	}
	return m, nil
}
