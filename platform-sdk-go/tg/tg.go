// Package tg is a Telegram Bot API client, written here rather than imported
// (UP-08, and the same rule for every bot on the platform).
//
// It covers the dozen methods the platform's bots use and nothing else. The
// value of owning it is not the code saved — it is knowing exactly what
// happens to the token, what happens on a 429, and what a network error looks
// like in a log. Each of those bit a previous version through a library it
// did not read. It knows no product and no domain (SDK-01): a bot decides
// what to send; this only sends it.
//
// # The token never appears in an error
//
// The token is part of the URL. Go's net/http puts the URL in every transport
// error it returns — `Post "https://api.telegram.org/bot123:ABC/sendMessage":
// dial tcp ...` — and an error is the most-copied string in any incident
// (G-35). Every error this package returns names the method and nothing that
// could contain the token.
package tg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// DefaultBase is the Bot API host.
const DefaultBase = "https://api.telegram.org"

// Client talks to one bot.
type Client struct {
	token atomic.Pointer[string]
	base  string
	http  *http.Client

	middleware atomic.Pointer[Middleware]
}

// New builds a client. The base is overridable for tests.
func New(token string, opts ...Option) (*Client, error) {
	c := &Client{
		base: DefaultBase,
		http: &http.Client{Timeout: 70 * time.Second}, // above the long-poll timeout
	}
	if err := c.SetToken(token); err != nil {
		return nil, err
	}
	for _, o := range opts {
		o(c)
	}
	return c, nil
}

// Option configures a client.
type Option func(*Client)

// WithBase points the client somewhere other than api.telegram.org.
func WithBase(base string) Option {
	return func(c *Client) { c.base = strings.TrimRight(base, "/") }
}

// WithHTTPClient replaces the transport.
func WithHTTPClient(h *http.Client) Option {
	return func(c *Client) { c.http = h }
}

// ── errors ─────────────────────────────────────────────────────────────────

// APIError is Telegram saying no.
type APIError struct {
	Method      string
	Code        int
	Description string

	// RetryAfter is set on 429: how long Telegram wants us to wait.
	RetryAfter time.Duration

	// MigrateToChatID is set when a group became a supergroup and has a new
	// id. Rare, but a bot that ignores it keeps sending to a chat that no
	// longer exists.
	MigrateToChatID int64
}

func (e *APIError) Error() string {
	return fmt.Sprintf("tg: %s: %d %s", e.Method, e.Code, e.Description)
}

// IsTooManyRequests reports a 429.
func (e *APIError) IsTooManyRequests() bool { return e.Code == 429 }

// IsBlocked reports that the user has blocked the bot or deleted their
// account: the message will never be delivered and should not be retried.
func (e *APIError) IsBlocked() bool {
	return e.Code == 403 || (e.Code == 400 && strings.Contains(e.Description, "chat not found"))
}

// IsBadFileID reports a file_id Telegram does not recognise — most often one
// that belongs to a different bot token (UP-05).
func (e *APIError) IsBadFileID() bool {
	return e.Code == 400 && (strings.Contains(e.Description, "wrong file identifier") ||
		strings.Contains(e.Description, "file is too big") ||
		strings.Contains(e.Description, "FILE_REFERENCE"))
}

// ── the call ───────────────────────────────────────────────────────────────

type response struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  *struct {
		RetryAfter      int   `json:"retry_after"`
		MigrateToChatID int64 `json:"migrate_to_chat_id"`
	} `json:"parameters"`
}

// call posts params as JSON and decodes the result into out, through the
// middleware when one is set.
//
// Every error path returns a message naming only the method: the URL, which
// holds the token, is never part of it.
func (c *Client) call(ctx context.Context, method string, params any, out any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("tg: %s: encode: %w", method, err)
	}
	send := func(ctx context.Context, body []byte) (json.RawMessage, error) { return c.post(ctx, method, body) }
	var result json.RawMessage
	if m := c.middleware.Load(); m != nil {
		result, err = (*m)(ctx, method, body, send)
	} else {
		result, err = send(ctx, body)
	}
	if err != nil {
		return err
	}
	if out != nil {
		if err := json.Unmarshal(result, out); err != nil {
			return fmt.Errorf("tg: %s: decode result: %w", method, err)
		}
	}
	return nil
}

// post sends one encoded request and returns the raw result.
func (c *Client) post(ctx context.Context, method string, body []byte) (json.RawMessage, error) {
	return c.postBody(ctx, method, "application/json", body)
}

func (c *Client) postBody(ctx context.Context, method, contentType string, body []byte) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/bot"+c.secret()+"/"+method, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("tg: %s: build request", method)
	}
	req.Header.Set("Content-Type", contentType)

	resp, err := c.http.Do(req)
	if err != nil {
		// err.Error() contains the URL and therefore the token. Keep only the
		// class of failure.
		return nil, fmt.Errorf("tg: %s: %w", method, classify(err))
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("tg: %s: reading response: %w", method, classify(err))
	}
	var r response
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("tg: %s: response is not JSON (HTTP %d)", method, resp.StatusCode)
	}
	if !r.OK {
		e := &APIError{Method: method, Code: r.ErrorCode, Description: r.Description}
		if r.Parameters != nil {
			e.RetryAfter = time.Duration(r.Parameters.RetryAfter) * time.Second
			e.MigrateToChatID = r.Parameters.MigrateToChatID
		}
		return nil, e
	}
	return r.Result, nil
}

// ErrNetwork is the class every transport failure is reported as.
var ErrNetwork = errors.New("network error")

// ErrTimeout is a request that ran out of time.
var ErrTimeout = errors.New("timeout")

// classify turns a transport error into one that carries no URL.
func classify(err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return ErrTimeout
	case errors.Is(err, context.Canceled):
		return context.Canceled
	default:
		return ErrNetwork
	}
}

// ── types, only what is used ───────────────────────────────────────────────

// User is a Telegram user or bot.
type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name,omitempty"`
	Username  string `json:"username,omitempty"`
	// IsPremium is set by Telegram on a Premium user only.
	IsPremium bool `json:"is_premium,omitempty"`
	// CanReadAllGroupMessages is set by getMe when privacy mode is off.
	CanReadAllGroupMessages bool `json:"can_read_all_group_messages,omitempty"`
}

// Chat is where a message is.
type Chat struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"` // private, group, supergroup, channel
	Title    string `json:"title,omitempty"`
	Username string `json:"username,omitempty"`
	// HasProtectedContent is set by getChat when nothing in the chat can be
	// forwarded.
	HasProtectedContent bool `json:"has_protected_content,omitempty"`
}

// FileRef is what every media kind has in common.
type FileRef struct {
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
	// FileSize is in bytes. Telegram's field is optional on every media kind,
	// so 0 means "not told", never "empty".
	FileSize int64 `json:"file_size,omitempty"`
	// FileName is the sender's name for a document, video or audio.
	FileName string `json:"file_name,omitempty"`
	// Emoji is the one a sticker stands for.
	Emoji string `json:"emoji,omitempty"`
}

// Message is the subset the bot reads.
type Message struct {
	MessageID           int64  `json:"message_id"`
	From                *User  `json:"from,omitempty"`
	Chat                Chat   `json:"chat"`
	Text                string `json:"text,omitempty"`
	Caption             string `json:"caption,omitempty"`
	HasProtectedContent bool   `json:"has_protected_content,omitempty"`

	// Entities and CaptionEntities carry the formatting of Text and Caption
	// (bold, links, spoilers); see MessageEntity in send_opts.go.
	Entities        []MessageEntity `json:"entities,omitempty"`
	CaptionEntities []MessageEntity `json:"caption_entities,omitempty"`

	Document  *FileRef  `json:"document,omitempty"`
	Photo     []FileRef `json:"photo,omitempty"` // sizes; the last is the largest
	Video     *FileRef  `json:"video,omitempty"`
	Audio     *FileRef  `json:"audio,omitempty"`
	Voice     *FileRef  `json:"voice,omitempty"`
	Animation *FileRef  `json:"animation,omitempty"`
	VideoNote *FileRef  `json:"video_note,omitempty"`
	Sticker   *FileRef  `json:"sticker,omitempty"`

	// MediaGroupID ties the messages of one album together.
	MediaGroupID string `json:"media_group_id,omitempty"`

	// UsersShared is the answer to a reply-keyboard request_users button.
	UsersShared *UsersShared `json:"users_shared,omitempty"`

	// ForwardFromChat is set on a message forwarded from a channel: the
	// easiest way for a person to tell a bot which channel they mean.
	ForwardFromChat *Chat `json:"forward_from_chat,omitempty"`

	// SenderChat is the channel a post was made as; a channel post has no From.
	SenderChat *Chat `json:"sender_chat,omitempty"`

	// ReplyMarkup is the inline keyboard under the message, when it has one.
	ReplyMarkup *InlineKeyboardMarkup `json:"reply_markup,omitempty"`

	// Date is when the message was sent, unix seconds.
	Date int64 `json:"date,omitempty"`

	// ReplyToMessage is the message this one answers. Telegram nests it one
	// level only, so a reply's own ReplyToMessage is never set.
	ReplyToMessage *Message `json:"reply_to_message,omitempty"`

	// ViaBot is set on a message sent through another bot's inline mode.
	ViaBot *User `json:"via_bot,omitempty"`

	// ForwardOrigin is set when the message is a forward; only its kind is read.
	ForwardOrigin *ForwardOrigin `json:"forward_origin,omitempty"`
	// IsAutomaticForward marks a channel post copied into its discussion group.
	IsAutomaticForward bool `json:"is_automatic_forward,omitempty"`

	// NewChatMembers and LeftChatMember are the join and leave service messages.
	NewChatMembers []User `json:"new_chat_members,omitempty"`
	LeftChatMember *User  `json:"left_chat_member,omitempty"`

	// MigrateToChatID is the service message of a group that became a
	// supergroup, sent in the old chat.
	MigrateToChatID int64 `json:"migrate_to_chat_id,omitempty"`
}

// ForwardOrigin says where a forwarded message came from: user, hidden_user,
// chat or channel. For a channel it also names the original post.
type ForwardOrigin struct {
	Type string `json:"type"`
	// Date is when the original was sent, unix seconds.
	Date int64 `json:"date,omitempty"`
	// Chat and MessageID are set for a channel origin only.
	Chat      *Chat `json:"chat,omitempty"`
	MessageID int64 `json:"message_id,omitempty"`
}

// CallbackQuery is a button press.
type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message,omitempty"`
	Data    string   `json:"data,omitempty"`
}

// InlineQuery is a search typed as @bot in any chat.
type InlineQuery struct {
	ID    string `json:"id"`
	From  User   `json:"from"`
	Query string `json:"query"`
}

// Update is one event from getUpdates.
type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message,omitempty"`
	CallbackQuery *CallbackQuery `json:"callback_query,omitempty"`
	InlineQuery   *InlineQuery   `json:"inline_query,omitempty"`

	// MyChatMember is the bot's own standing changing in a chat (added,
	// removed, promoted, demoted). Telegram sends it only when asked for it in
	// allowed_updates.
	MyChatMember *ChatMemberUpdated `json:"my_chat_member,omitempty"`

	// ChannelPost is a new post in a channel the bot administers. Telegram
	// sends it only when asked for it in allowed_updates.
	ChannelPost *Message `json:"channel_post,omitempty"`

	// ChatMember is another user's standing changing in a chat the bot
	// administers. Never sent by default; ask for it in allowed_updates.
	ChatMember *ChatMemberUpdated `json:"chat_member,omitempty"`

	// MessageReaction is a user's reaction changing on a message. Sent only
	// when named in allowed_updates, and only where the bot is an admin
	// (BOTAPI_FACTS.md).
	MessageReaction *MessageReactionUpdated `json:"message_reaction,omitempty"`

	// ChatJoinRequest is a user asking to join a chat through a link that
	// needs approval. Sent only when named in allowed_updates, and only to a
	// bot that is an admin with the right to invite users.
	ChatJoinRequest *ChatJoinRequest `json:"chat_join_request,omitempty"`

	// StoppedMessageGeneration is the user pressing Stop on a draft the bot
	// streams with can_stop. Sent only when named in allowed_updates.
	StoppedMessageGeneration *MessageGenerationStopped `json:"stopped_message_generation,omitempty"`
}

// ChatMember is a user's standing in a chat.
type ChatMember struct {
	Status string `json:"status"`
	User   User   `json:"user"`

	// IsMember is present on a restricted member only: a user who was
	// restricted and then left is still "restricted", with IsMember false. A
	// pointer so "absent" is not mistaken for "false".
	IsMember *bool `json:"is_member,omitempty"`

	// CanInviteUsers is set on an administrator that may create invite links.
	CanInviteUsers bool `json:"can_invite_users,omitempty"`

	// The posting rights of a channel administrator.
	CanPostMessages   bool `json:"can_post_messages,omitempty"`
	CanEditMessages   bool `json:"can_edit_messages,omitempty"`
	CanDeleteMessages bool `json:"can_delete_messages,omitempty"`
}

// ChatInviteLink is the invite link a member joined through.
type ChatInviteLink struct {
	InviteLink string `json:"invite_link"`
	Name       string `json:"name,omitempty"`
	Creator    User   `json:"creator"`
	// CreatesJoinRequest is true for a link where joining needs approval.
	CreatesJoinRequest bool `json:"creates_join_request,omitempty"`
	// IsPrimary is true for the chat's primary link, which no campaign may use.
	IsPrimary bool `json:"is_primary,omitempty"`
	// ExpireDate is when the link stops working (unix seconds); 0: never.
	ExpireDate int64 `json:"expire_date,omitempty"`
	// MemberLimit caps how many may join through the link; 0: unlimited.
	MemberLimit int `json:"member_limit,omitempty"`
}

// ChatMemberUpdated is a change of someone's standing in a chat
// (https://core.telegram.org/bots/api#chatmemberupdated).
type ChatMemberUpdated struct {
	Chat           Chat            `json:"chat"`
	From           User            `json:"from"`
	Date           int64           `json:"date"` // unix seconds
	OldChatMember  ChatMember      `json:"old_chat_member"`
	NewChatMember  ChatMember      `json:"new_chat_member"`
	InviteLink     *ChatInviteLink `json:"invite_link,omitempty"`
	ViaJoinRequest bool            `json:"via_join_request,omitempty"`
}

// InlineKeyboardButton is one button.
type InlineKeyboardButton struct {
	Text         string `json:"text"`
	URL          string `json:"url,omitempty"`
	CallbackData string `json:"callback_data,omitempty"`
	// Style colors the button: "primary", "success" or "danger" (empty = default).
	Style string `json:"style,omitempty"`
	// CopyText makes the button copy a text to the clipboard on tap.
	CopyText *CopyTextButton `json:"copy_text,omitempty"`
	// WebApp opens a Mini App (private chats only).
	WebApp *WebAppInfo `json:"web_app,omitempty"`
	// IconCustomEmojiID shows a custom emoji before the text (botkit/emoji
	// fills it in; it needs the bot owner to have Premium).
	IconCustomEmojiID string `json:"icon_custom_emoji_id,omitempty"`
}

// CopyTextButton is the text copied by a copy_text button (1-256 characters).
type CopyTextButton struct {
	Text string `json:"text"`
}

// InlineKeyboardMarkup is rows of buttons.
type InlineKeyboardMarkup struct {
	InlineKeyboard [][]InlineKeyboardButton `json:"inline_keyboard"`
}

// ── methods ────────────────────────────────────────────────────────────────

// GetMe identifies the bot. Called at startup: a token that does not answer
// here is a token that will not answer anywhere.
func (c *Client) GetMe(ctx context.Context) (User, error) {
	var u User
	err := c.call(ctx, "getMe", struct{}{}, &u)
	return u, err
}

// GetUpdates long-polls.
//
// offset is the next update id wanted, i.e. the last one seen plus one. Passing
// it is what acknowledges the previous batch; a bot that forgets receives the
// same updates forever.
func (c *Client) GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]Update, error) {
	return c.GetUpdatesFor(ctx, offset, timeout, []string{"message", "callback_query", "inline_query"})
}

// GetUpdatesFor long-polls for the given update kinds. Some kinds
// (my_chat_member is sent by default, chat_member is not) arrive only when
// named here, so a bot that wants them must ask.
func (c *Client) GetUpdatesFor(ctx context.Context, offset int64, timeout time.Duration, allowed []string) ([]Update, error) {
	var out []Update
	err := c.call(ctx, "getUpdates", map[string]any{
		"offset":          offset,
		"timeout":         int(timeout / time.Second),
		"allowed_updates": allowed,
	}, &out)
	return out, err
}

// SendMessage sends text, optionally with a keyboard.
func (c *Client) SendMessage(ctx context.Context, chatID int64, text string, keyboard *InlineKeyboardMarkup) (Message, error) {
	params := map[string]any{"chat_id": chatID, "text": text, "parse_mode": "HTML"}
	if keyboard != nil {
		params["reply_markup"] = keyboard
	}
	var m Message
	err := c.call(ctx, "sendMessage", params, &m)
	return m, err
}

// EditMessageText changes a message the bot sent.
func (c *Client) EditMessageText(ctx context.Context, chatID, messageID int64, text string, keyboard *InlineKeyboardMarkup) error {
	params := map[string]any{"chat_id": chatID, "message_id": messageID, "text": text, "parse_mode": "HTML"}
	if keyboard != nil {
		params["reply_markup"] = keyboard
	}
	return c.call(ctx, "editMessageText", params, nil)
}

// EditMessageCaption changes the caption (HTML) and buttons of a media message
// the bot sent; a nil keyboard leaves the buttons as they are, an empty one
// removes them.
func (c *Client) EditMessageCaption(ctx context.Context, chatID, messageID int64, caption string, keyboard *InlineKeyboardMarkup) error {
	params := map[string]any{"chat_id": chatID, "message_id": messageID, "caption": caption, "parse_mode": "HTML"}
	if keyboard != nil {
		params["reply_markup"] = keyboard
	}
	return c.call(ctx, "editMessageCaption", params, nil)
}

// DeleteMessage removes one of the bot's messages. Telegram allows this for
// 48 hours after sending.
func (c *Client) DeleteMessage(ctx context.Context, chatID, messageID int64) error {
	return c.call(ctx, "deleteMessage", map[string]any{"chat_id": chatID, "message_id": messageID}, nil)
}

// SendFile sends one stored file by kind and file_id.
//
// A file_id only works for the bot that received it; a stale one comes back as
// an APIError whose IsBadFileID is true. The gate refuses those before getting
// here, so reaching this error means the fingerprint check was bypassed.
func (c *Client) SendFile(ctx context.Context, chatID int64, kind, fileID, caption string) (Message, error) {
	return c.SendFileOpts(ctx, chatID, kind, fileID, caption, SendOpts{})
}

// methodFor maps a stored kind to the Bot API method and its file parameter.
func methodFor(kind string) (method, field string) {
	switch kind {
	case "document":
		return "sendDocument", "document"
	case "photo":
		return "sendPhoto", "photo"
	case "video":
		return "sendVideo", "video"
	case "audio":
		return "sendAudio", "audio"
	case "voice":
		return "sendVoice", "voice"
	case "animation":
		return "sendAnimation", "animation"
	case "video_note":
		return "sendVideoNote", "video_note"
	case "sticker":
		return "sendSticker", "sticker"
	}
	return "", ""
}

// InputMedia is one item of a media group.
type InputMedia struct {
	Type    string `json:"type"` // photo, video, document, audio
	Media   string `json:"media"`
	Caption string `json:"caption,omitempty"`
}

// SendMediaGroup sends 2..10 items as one album. Telegram allows photos and
// videos together, or all documents, or all audios — a mixed group is refused
// by Telegram, so the caller groups compatible kinds.
func (c *Client) SendMediaGroup(ctx context.Context, chatID int64, media []InputMedia) ([]Message, error) {
	if len(media) < 2 || len(media) > 10 {
		return nil, fmt.Errorf("tg: a media group holds 2 to 10 items, not %d", len(media))
	}
	var out []Message
	err := c.call(ctx, "sendMediaGroup", map[string]any{"chat_id": chatID, "media": media}, &out)
	return out, err
}

// GetChatMember asks about a user's standing in a chat the bot can see into.
func (c *Client) GetChatMember(ctx context.Context, chatID, userID int64) (ChatMember, error) {
	var m ChatMember
	err := c.call(ctx, "getChatMember", map[string]any{"chat_id": chatID, "user_id": userID}, &m)
	return m, err
}

// GetChat looks a chat up by numeric id or "@username": the way a person
// tells a bot which channel they mean when they cannot forward a post.
func (c *Client) GetChat(ctx context.Context, ref string) (Chat, error) {
	var ch Chat
	err := c.call(ctx, "getChat", map[string]any{"chat_id": ref}, &ch)
	return ch, err
}

// AnswerCallbackQuery acknowledges a button press, optionally with a toast.
func (c *Client) AnswerCallbackQuery(ctx context.Context, id, text string, alert bool) error {
	return c.call(ctx, "answerCallbackQuery", map[string]any{
		"callback_query_id": id, "text": text, "show_alert": alert,
	}, nil)
}

// InlineResult is one entry in an inline query answer.
type InlineResult struct {
	Type                string `json:"type"` // "article"
	ID                  string `json:"id"`
	Title               string `json:"title"`
	Description         string `json:"description,omitempty"`
	InputMessageContent struct {
		MessageText string `json:"message_text"`
	} `json:"input_message_content"`
}

// AnswerInlineQuery answers a search.
func (c *Client) AnswerInlineQuery(ctx context.Context, id string, results []InlineResult) error {
	if results == nil {
		results = []InlineResult{}
	}
	return c.call(ctx, "answerInlineQuery", map[string]any{
		"inline_query_id": id, "results": results, "cache_time": 30, "is_personal": true,
	}, nil)
}

// Extract reports the media a message carries, if any: its kind, file_id and
// file_unique_id. For photos it picks the largest size.
func Extract(m *Message) (kind string, ref FileRef, ok bool) {
	switch {
	case m.Document != nil:
		return "document", *m.Document, true
	case len(m.Photo) > 0:
		return "photo", m.Photo[len(m.Photo)-1], true
	case m.Video != nil:
		return "video", *m.Video, true
	case m.Audio != nil:
		return "audio", *m.Audio, true
	case m.Voice != nil:
		return "voice", *m.Voice, true
	case m.Animation != nil:
		return "animation", *m.Animation, true
	case m.VideoNote != nil:
		return "video_note", *m.VideoNote, true
	case m.Sticker != nil:
		return "sticker", *m.Sticker, true
	}
	return "", FileRef{}, false
}
