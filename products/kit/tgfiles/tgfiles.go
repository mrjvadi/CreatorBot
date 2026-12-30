// Package tgfiles (shared by the products; moved from the uploader) is the part of the Bot API that moves files and asks about
// the bot's own standing in a chat: sending a document from memory, downloading
// a file the user sent, and checking that the bot may post in a channel.
//
// The shared SDK client has none of these (no multipart upload, no getFile, and
// its ChatMember has no can_post_messages); they are SDK candidates.
//
// A request URL contains the bot token, so no error from here ever carries the
// transport's text: a transport failure is reported as the class tg.ErrNetwork
// and a Telegram refusal as *tg.APIError.
package tgfiles

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Client talks to one bot.
type Client struct {
	token string
	base  string
	http  *http.Client
}

// New builds a client. base is the Bot API host ("" is api.telegram.org); a
// nil httpClient gets a sensible timeout.
func New(token, base string, httpClient *http.Client) *Client {
	if base == "" {
		base = tg.DefaultBase
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 120 * time.Second}
	}
	return &Client{token: token, base: strings.TrimRight(base, "/"), http: httpClient}
}

// BotID is the numeric id in front of the colon of the token.
func (c *Client) BotID() int64 {
	id, _, _ := strings.Cut(c.token, ":")
	n, _ := strconv.ParseInt(id, 10, 64)
	return n
}

type envelope struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  *struct {
		RetryAfter      int   `json:"retry_after"`
		MigrateToChatID int64 `json:"migrate_to_chat_id"`
	} `json:"parameters"`
}

func (c *Client) do(ctx context.Context, method, contentType string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/bot"+c.token+"/"+method, body)
	if err != nil {
		return fmt.Errorf("tg: %s: build request", method)
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return context.Canceled
		}
		return fmt.Errorf("tg: %s: %w", method, tg.ErrNetwork) // err.Error() would carry the token
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var e envelope
	if err := json.Unmarshal(raw, &e); err != nil {
		return fmt.Errorf("tg: %s: response is not JSON (HTTP %d)", method, resp.StatusCode)
	}
	if !e.OK {
		ae := &tg.APIError{Method: method, Code: e.ErrorCode, Description: e.Description}
		if e.Parameters != nil {
			ae.RetryAfter = time.Duration(e.Parameters.RetryAfter) * time.Second
			ae.MigrateToChatID = e.Parameters.MigrateToChatID
		}
		return ae
	}
	if out != nil {
		if err := json.Unmarshal(e.Result, out); err != nil {
			return fmt.Errorf("tg: %s: decode result", method)
		}
	}
	return nil
}

func (c *Client) json(ctx context.Context, method string, params any, out any) error {
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.do(ctx, method, "application/json", bytes.NewReader(b), out)
}

// SendDocument uploads data as a file named name.
func (c *Client) SendDocument(ctx context.Context, chat int64, name string, data []byte, caption string) (tg.Message, error) {
	return c.upload(ctx, "sendDocument", "document", chat, name, data, caption, nil)
}

// SendPhoto uploads an image (PNG or JPEG bytes) with an HTML caption and an
// optional inline keyboard.
func (c *Client) SendPhoto(ctx context.Context, chat int64, name string, data []byte, caption string, kb *tg.InlineKeyboardMarkup) (tg.Message, error) {
	return c.upload(ctx, "sendPhoto", "photo", chat, name, data, caption, kb)
}

func (c *Client) upload(ctx context.Context, method, field string, chat int64, name string, data []byte, caption string, kb *tg.InlineKeyboardMarkup) (tg.Message, error) {
	var buf bytes.Buffer
	buf.Grow(len(data) + len(caption) + 2048) // one allocation for the body, not a doubling series
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("chat_id", strconv.FormatInt(chat, 10))
	if caption != "" {
		_ = mw.WriteField("caption", caption)
		if field == "photo" {
			_ = mw.WriteField("parse_mode", "HTML")
		}
	}
	if kb != nil {
		raw, err := json.Marshal(kb)
		if err != nil {
			return tg.Message{}, err
		}
		_ = mw.WriteField("reply_markup", string(raw))
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, field, name))
	h.Set("Content-Type", "application/octet-stream")
	part, err := mw.CreatePart(h)
	if err != nil {
		return tg.Message{}, err
	}
	if _, err := part.Write(data); err != nil {
		return tg.Message{}, err
	}
	if err := mw.Close(); err != nil {
		return tg.Message{}, err
	}
	var m tg.Message
	err = c.do(ctx, method, mw.FormDataContentType(), &buf, &m)
	return m, err
}

// ErrTooLarge is returned by Download for a file over the limit.
var ErrTooLarge = errors.New("the file is too large")

// Download fetches a file the bot can see, up to max bytes.
func (c *Client) Download(ctx context.Context, fileID string, max int64) ([]byte, error) {
	var f struct {
		FilePath string `json:"file_path"`
		FileSize int64  `json:"file_size"`
	}
	if err := c.json(ctx, "getFile", map[string]any{"file_id": fileID}, &f); err != nil {
		return nil, err
	}
	if f.FileSize > max {
		return nil, ErrTooLarge
	}
	if f.FilePath == "" {
		return nil, fmt.Errorf("tg: getFile: no file path")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/file/bot"+c.token+"/"+f.FilePath, nil)
	if err != nil {
		return nil, fmt.Errorf("tg: download: build request")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tg: download: %w", tg.ErrNetwork)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tg: download: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, fmt.Errorf("tg: download: %w", tg.ErrNetwork)
	}
	if int64(len(data)) > max {
		return nil, ErrTooLarge
	}
	return data, nil
}

// Why a chat cannot be the storage channel.
const (
	ReasonOK         = ""
	ReasonNotFound   = "not_found"   // the bot cannot see the chat
	ReasonNotAdmin   = "not_admin"   // the bot is in the chat but not an admin
	ReasonCannotPost = "cannot_post" // an admin of a channel without the post right
	ReasonPrivate    = "private"     // a private chat is not a channel
)

// Rights is what the bot may do in a chat.
type Rights struct {
	ChatID int64
	Title  string
	Type   string
	// Reason is ReasonOK when the bot is an admin that can post.
	Reason string
}

// OK reports whether the chat can be a storage channel.
func (r Rights) OK() bool { return r.Reason == ReasonOK }

// BotRights asks Telegram whether the bot is an administrator that may post in
// chat. A channel needs the can_post_messages right; a group or supergroup
// needs administrator status. Anything Telegram refuses outright means the bot
// cannot see the chat (ReasonNotFound), never an error to retry.
func (c *Client) BotRights(ctx context.Context, chat int64) (Rights, error) {
	var ch tg.Chat
	if err := c.json(ctx, "getChat", map[string]any{"chat_id": chat}, &ch); err != nil {
		var ae *tg.APIError
		if errors.As(err, &ae) && (ae.Code == 400 || ae.Code == 403 || ae.Code == 404) {
			return Rights{ChatID: chat, Reason: ReasonNotFound}, nil
		}
		return Rights{}, err
	}
	r := Rights{ChatID: chat, Title: ch.Title, Type: ch.Type}
	if ch.Type == "private" {
		r.Reason = ReasonPrivate
		return r, nil
	}
	return c.memberRights(ctx, chat, ch, r)
}

// memberRights fills in what the bot's own membership of the chat allows.
func (c *Client) memberRights(ctx context.Context, chat int64, ch tg.Chat, r Rights) (Rights, error) {
	var m struct {
		Status          string `json:"status"`
		CanPostMessages *bool  `json:"can_post_messages"`
	}
	if err := c.json(ctx, "getChatMember", map[string]any{"chat_id": chat, "user_id": c.BotID()}, &m); err != nil {
		var ae *tg.APIError
		if errors.As(err, &ae) && (ae.Code == 400 || ae.Code == 403) {
			r.Reason = ReasonNotAdmin
			return r, nil
		}
		return Rights{}, err
	}
	switch m.Status {
	case "creator":
	case "administrator":
		// can_post_messages is sent for channels only; absent means "yes" for a
		// group, where any administrator may send.
		if ch.Type == "channel" && (m.CanPostMessages == nil || !*m.CanPostMessages) {
			r.Reason = ReasonCannotPost
		}
	default:
		r.Reason = ReasonNotAdmin
	}
	return r, nil
}

// Me is what getMe says about a token.
type Me struct {
	ID       int64
	Username string
}

// GetMe asks Telegram who the token belongs to. A refused token is a
// *tg.APIError with Code 401 (or 404); the error never carries the token.
func (c *Client) GetMe(ctx context.Context) (Me, error) {
	var out struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}
	if err := c.json(ctx, "getMe", struct{}{}, &out); err != nil {
		return Me{}, err
	}
	return Me{ID: out.ID, Username: out.Username}, nil
}
