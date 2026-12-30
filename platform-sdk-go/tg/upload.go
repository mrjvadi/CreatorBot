package tg

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
)

// Upload is a file sent from this side.
type Upload struct {
	// Kind is "document", "photo", "video", "audio", "voice" or "animation".
	Kind, Name, Caption string
	Content             io.Reader
	// Opts, when it sets entities, a keyboard or a reply, replaces the HTML
	// reading of Caption with those entities.
	Opts SendOpts
}

// SendUpload sends a file of at most 50 MB (10 MB for a photo), streaming it.
// The caption is HTML. The request is multipart, so a Middleware does not see
// it. It is bounded by ctx, not by the client's timeout, which a large file
// would outlast.
func (c *Client) SendUpload(ctx context.Context, chatID int64, u Upload) (Message, error) {
	method, field := methodFor(u.Kind)
	if method == "" {
		return Message{}, fmt.Errorf("tg: upload: unknown kind %q", u.Kind)
	}
	pr, pw := io.Pipe()
	w := multipart.NewWriter(pw)
	go func() { _ = pw.CloseWithError(writeUpload(w, chatID, field, u)) }()
	defer func() { _ = pr.Close() }()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/bot"+c.secret()+"/"+method, pr)
	if err != nil {
		return Message{}, fmt.Errorf("tg: %s: build request", method)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	client := *c.http
	client.Timeout = 0
	resp, err := client.Do(req)
	if err != nil {
		return Message{}, fmt.Errorf("tg: %s: %w", method, classify(err))
	}
	defer resp.Body.Close()
	var r response
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&r); err != nil {
		return Message{}, fmt.Errorf("tg: %s: response is not JSON (HTTP %d)", method, resp.StatusCode)
	}
	if !r.OK {
		return Message{}, &APIError{Method: method, Code: r.ErrorCode, Description: r.Description}
	}
	var m Message
	if err := json.Unmarshal(r.Result, &m); err != nil {
		return Message{}, fmt.Errorf("tg: %s: decode result: %w", method, err)
	}
	return m, nil
}

func writeUpload(w *multipart.Writer, chatID int64, field string, u Upload) error {
	if err := w.WriteField("chat_id", strconv.FormatInt(chatID, 10)); err != nil {
		return err
	}
	if err := writeCaption(w, u); err != nil {
		return err
	}
	part, err := w.CreateFormFile(field, u.Name)
	if err != nil {
		return err
	}
	if _, err := io.Copy(part, u.Content); err != nil {
		return err
	}
	return w.Close()
}

// writeCaption writes the caption and the options as form fields; structured
// values travel as JSON, which the Bot API accepts in multipart requests.
func writeCaption(w *multipart.Writer, u Upload) error {
	fields := map[string]any{}
	if u.Caption != "" {
		fields["caption"] = u.Caption
	}
	switch {
	case len(u.Opts.CaptionEntities) > 0:
		fields["caption_entities"] = u.Opts.CaptionEntities
	case u.Caption != "":
		fields["parse_mode"] = "HTML"
	}
	if u.Opts.ReplyMarkup != nil {
		fields["reply_markup"] = u.Opts.ReplyMarkup
	}
	if u.Opts.ReplyTo != 0 {
		fields["reply_parameters"] = map[string]any{"message_id": u.Opts.ReplyTo}
	}
	for name, v := range fields {
		text, ok := v.(string)
		if !ok {
			raw, err := json.Marshal(v)
			if err != nil {
				return err
			}
			text = string(raw)
		}
		if err := w.WriteField(name, text); err != nil {
			return err
		}
	}
	return nil
}

// SendPoll opens a regular, anonymous poll.
func (c *Client) SendPoll(ctx context.Context, chatID int64, question string, options []string) error {
	list := make([]map[string]string, len(options))
	for i, o := range options {
		list[i] = map[string]string{"text": o}
	}
	return c.call(ctx, "sendPoll", map[string]any{"chat_id": chatID, "question": question, "options": list}, nil)
}
