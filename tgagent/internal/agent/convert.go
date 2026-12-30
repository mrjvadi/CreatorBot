package agent

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/mrjvadi/tgagent/internal/toolerr"
)

// PeerBrief is a compact description of a sender or chat.
type PeerBrief struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind,omitempty"`
	Username string `json:"username,omitempty"`
	Name     string `json:"name,omitempty"`
}

// Button is one keyboard button with its position (zero based).
type Button struct {
	Row  int    `json:"row"`
	Col  int    `json:"col"`
	Text string `json:"text"`
	// Kind: text, callback, url, switch_inline, request_phone, request_geo,
	// request_poll, request_peer, web_app, buy, game, url_auth, user_profile, copy, other.
	Kind string `json:"kind"`
	Data string `json:"data,omitempty"` // callback data, when valid UTF-8
	URL  string `json:"url,omitempty"`
}

// Markup is a message's reply markup.
type Markup struct {
	Kind    string     `json:"kind"` // inline, reply_keyboard, remove_keyboard, force_reply
	Rows    [][]Button `json:"rows,omitempty"`
	Buttons []Button   `json:"-"`
}

// Forward describes where a forwarded message came from.
type Forward struct {
	From string `json:"from,omitempty"`
	Date string `json:"date,omitempty"`
}

// Media is a short summary of attached media.
type Media struct {
	Type     string `json:"type"`
	Filename string `json:"filename,omitempty"`
	Mime     string `json:"mime,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Title    string `json:"title,omitempty"`
	URL      string `json:"url,omitempty"`
	// ID is the document or photo id as a decimal string (the same file keeps
	// the same id across chats and forwards). Access hashes and file
	// references are never exposed.
	ID       string  `json:"id,omitempty"`
	Duration float64 `json:"duration,omitempty"`
	Width    int     `json:"width,omitempty"`
	Height   int     `json:"height,omitempty"`
}

// Message is the JSON shape of one message. Everything in it that came from
// Telegram is attacker-controlled data.
type Message struct {
	ID        int        `json:"id"`
	Date      string     `json:"date,omitempty"`
	EditDate  string     `json:"edit_date,omitempty"`
	Out       bool       `json:"out"`
	Chat      *PeerBrief `json:"chat,omitempty"`
	Sender    *PeerBrief `json:"sender,omitempty"`
	Text      string     `json:"text,omitempty"`
	ReplyToID int        `json:"reply_to_id,omitempty"`
	Forward   *Forward   `json:"forward,omitempty"`
	Media     *Media     `json:"media,omitempty"`
	Markup    *Markup    `json:"reply_markup,omitempty"`
	// Links are the text links and plain urls of the message body.
	Links   []Link `json:"links,omitempty"`
	Service string `json:"service,omitempty"`
	Views   int    `json:"views,omitempty"`
	// GroupedID is the album id (decimal string) shared by every message of one album.
	GroupedID string `json:"grouped_id,omitempty"`
	// NoForwards is true when Telegram marks the message or its channel/group
	// as protected content (forwarding and saving are forbidden).
	NoForwards bool `json:"noforwards,omitempty"`
	Untrusted  bool `json:"untrusted"`

	editUnix int
}

func ts(unix int) string {
	if unix == 0 {
		return ""
	}
	return time.Unix(int64(unix), 0).UTC().Format(time.RFC3339)
}

func (r *Resolver) brief(pc tg.PeerClass) *PeerBrief {
	if pc == nil {
		return nil
	}
	if p, ok := r.FromPeerClass(pc); ok {
		name := p.Title
		return &PeerBrief{ID: p.ID, Kind: p.Kind, Username: p.Username, Name: name}
	}
	switch v := pc.(type) {
	case *tg.PeerUser:
		return &PeerBrief{ID: v.UserID, Kind: "user"}
	case *tg.PeerChat:
		return &PeerBrief{ID: -v.ChatID, Kind: "chat"}
	case *tg.PeerChannel:
		return &PeerBrief{ID: -1000000000000 - v.ChannelID, Kind: "channel"}
	}
	return nil
}

// isOwn is the one rule for "this message is the account's own": Telegram's
// out flag, or the sender is the account's own user id. In Saved Messages
// Telegram reports out=false with from and peer both equal to the account, so
// the flag alone is wrong there.
//
// Channels: a broadcast post carries no from_id (post_author is only a display
// name and is not compared), so it is own only when out is set. A supergroup
// message sent as the account has from_id = the account and is own. A post
// sent anonymously as the channel has from_id = the channel and is not.
func (r *Resolver) isOwn(m *tg.Message) bool {
	if m.Out {
		return true
	}
	if u, ok := m.FromID.(*tg.PeerUser); ok && u.UserID == r.selfID {
		return true
	}
	// Saved Messages: real Telegram sends no from_id and out=false there. A
	// message in the account's own chat was written by the account, unless it
	// was forwarded in (and a forward can't be edited anyway).
	if p, ok := m.PeerID.(*tg.PeerUser); ok && m.FromID == nil && p.UserID == r.selfID {
		_, forwarded := m.GetFwdFrom()
		return !forwarded
	}
	return false
}

// convertMessage turns a tg message into the JSON shape. Empty messages return false.
func (r *Resolver) convertMessage(mc tg.MessageClass) (Message, bool) {
	switch m := mc.(type) {
	case *tg.Message:
		own := r.isOwn(m)
		out := Message{ID: m.ID, Date: ts(m.Date), EditDate: ts(m.EditDate), editUnix: m.EditDate,
			Out: own, Text: m.Message, Untrusted: true, Chat: r.brief(m.PeerID)}
		if m.Views != 0 {
			out.Views = m.Views
		}
		if g, ok := m.GetGroupedID(); ok {
			out.GroupedID = strconv.FormatInt(g, 10)
		}
		out.NoForwards = m.Noforwards || r.chatNoForwards(m.PeerID)
		if m.FromID != nil {
			out.Sender = r.brief(m.FromID)
		} else if own {
			out.Sender = &PeerBrief{ID: r.selfID, Kind: "saved", Name: "me"}
		} else {
			out.Sender = r.brief(m.PeerID)
		}
		if rt, ok := m.ReplyTo.(*tg.MessageReplyHeader); ok {
			out.ReplyToID = rt.ReplyToMsgID
		}
		if f, ok := m.GetFwdFrom(); ok {
			fw := &Forward{Date: ts(f.Date)}
			if from, ok := f.GetFromID(); ok {
				if b := r.brief(from); b != nil {
					fw.From = b.Name
					if b.Username != "" {
						fw.From = "@" + b.Username
					}
					if fw.From == "" {
						fw.From = "id:" + itoa(b.ID)
					}
				}
			} else if n, ok := f.GetFromName(); ok {
				fw.From = n
			}
			out.Forward = fw
		}
		if m.Media != nil {
			out.Media = summarizeMedia(m.Media)
		}
		if m.ReplyMarkup != nil {
			out.Markup = convertMarkup(m.ReplyMarkup)
		}
		out.Links = convertLinks(m.Message, m.Entities)
		return out, true
	case *tg.MessageService:
		return Message{ID: m.ID, Date: ts(m.Date), Out: m.Out, Untrusted: true, Chat: r.brief(m.PeerID),
			Service: strings.TrimPrefix(strings.TrimSuffix(typeName(m.Action), "Class"), "MessageAction")}, true
	}
	return Message{}, false
}

func itoa(i int64) string {
	b := [20]byte{}
	n := len(b)
	neg := i < 0
	if neg {
		i = -i
	}
	for {
		n--
		b[n] = byte('0' + i%10)
		i /= 10
		if i == 0 {
			break
		}
	}
	if neg {
		n--
		b[n] = '-'
	}
	return string(b[n:])
}

func typeName(a tg.MessageActionClass) string {
	if a == nil {
		return ""
	}
	n := ""
	type namer interface{ TypeName() string }
	if v, ok := a.(namer); ok {
		n = v.TypeName()
	}
	return n
}

func summarizeMedia(mc tg.MessageMediaClass) *Media {
	switch m := mc.(type) {
	case *tg.MessageMediaPhoto:
		out := &Media{Type: "photo"}
		if p, ok := m.Photo.(*tg.Photo); ok {
			out.ID = strconv.FormatInt(p.ID, 10)
			out.Width, out.Height, out.Size = largestPhotoSize(p.Sizes)
		}
		return out
	case *tg.MessageMediaDocument:
		out := &Media{Type: "document"}
		d, ok := m.Document.(*tg.Document)
		if !ok {
			return out
		}
		out.Mime, out.Size, out.ID = d.MimeType, d.Size, strconv.FormatInt(d.ID, 10)
		for _, at := range d.Attributes {
			switch a := at.(type) {
			case *tg.DocumentAttributeFilename:
				out.Filename = a.FileName
			case *tg.DocumentAttributeVideo:
				out.Type = "video"
				out.Duration, out.Width, out.Height = a.Duration, a.W, a.H
				if a.RoundMessage {
					out.Type = "video_note"
				}
			case *tg.DocumentAttributeAudio:
				out.Type = "audio"
				if a.Voice {
					out.Type = "voice"
				}
				out.Title = a.Title
				out.Duration = float64(a.Duration)
			case *tg.DocumentAttributeImageSize:
				out.Width, out.Height = a.W, a.H
			case *tg.DocumentAttributeSticker:
				out.Type = "sticker"
			case *tg.DocumentAttributeAnimated:
				if out.Type == "document" {
					out.Type = "gif"
				}
			}
		}
		return out
	case *tg.MessageMediaWebPage:
		out := &Media{Type: "webpage"}
		if wp, ok := m.Webpage.(*tg.WebPage); ok {
			out.URL, out.Title = wp.URL, wp.Title
		}
		return out
	case *tg.MessageMediaGeo, *tg.MessageMediaGeoLive:
		return &Media{Type: "location"}
	case *tg.MessageMediaVenue:
		return &Media{Type: "venue", Title: m.Title}
	case *tg.MessageMediaContact:
		return &Media{Type: "contact", Title: strings.TrimSpace(m.FirstName + " " + m.LastName)}
	case *tg.MessageMediaPoll:
		return &Media{Type: "poll", Title: m.Poll.Question.Text}
	case *tg.MessageMediaDice:
		return &Media{Type: "dice", Title: m.Emoticon}
	case *tg.MessageMediaGame:
		return &Media{Type: "game", Title: m.Game.Title}
	case *tg.MessageMediaInvoice:
		return &Media{Type: "invoice", Title: m.Title}
	}
	return &Media{Type: "other"}
}

// largestPhotoSize returns the dimensions and byte size of the biggest
// rendition; byte size is 0 when Telegram reports none.
func largestPhotoSize(sizes []tg.PhotoSizeClass) (w, h int, size int64) {
	for _, sc := range sizes {
		switch v := sc.(type) {
		case *tg.PhotoSize:
			if v.W*v.H >= w*h {
				w, h, size = v.W, v.H, int64(v.Size)
			}
		case *tg.PhotoSizeProgressive:
			if v.W*v.H >= w*h {
				w, h, size = v.W, v.H, 0
				if n := len(v.Sizes); n > 0 {
					size = int64(v.Sizes[n-1])
				}
			}
		}
	}
	return w, h, size
}

func convertButton(row, col int, b tg.KeyboardButtonClass) Button {
	out := Button{Row: row, Col: col, Text: b.GetText(), Kind: "other"}
	switch v := b.(type) {
	case *tg.KeyboardButton:
		out.Kind = "text"
	case *tg.KeyboardButtonURL:
		out.Kind, out.URL = "url", v.URL
	case *tg.KeyboardButtonCallback:
		out.Kind = "callback"
		if utf8.Valid(v.Data) {
			out.Data = string(v.Data)
		}
	case *tg.KeyboardButtonSwitchInline:
		out.Kind = "switch_inline"
	case *tg.KeyboardButtonRequestPhone:
		out.Kind = "request_phone"
	case *tg.KeyboardButtonRequestGeoLocation:
		out.Kind = "request_geo"
	case *tg.KeyboardButtonRequestPoll:
		out.Kind = "request_poll"
	case *tg.KeyboardButtonRequestPeer:
		out.Kind = "request_peer"
	case *tg.KeyboardButtonWebView:
		out.Kind, out.URL = "web_app", v.URL
	case *tg.KeyboardButtonSimpleWebView:
		out.Kind, out.URL = "web_app", v.URL
	case *tg.KeyboardButtonBuy:
		out.Kind = "buy"
	case *tg.KeyboardButtonGame:
		out.Kind = "game"
	case *tg.KeyboardButtonURLAuth:
		out.Kind, out.URL = "url_auth", v.URL
	case *tg.KeyboardButtonUserProfile:
		out.Kind = "user_profile"
	case *tg.KeyboardButtonCopy:
		out.Kind = "copy"
	}
	return out
}

func convertMarkup(rm tg.ReplyMarkupClass) *Markup {
	var rows []tg.KeyboardButtonRow
	mk := &Markup{}
	switch v := rm.(type) {
	case *tg.ReplyInlineMarkup:
		mk.Kind, rows = "inline", v.Rows
	case *tg.ReplyKeyboardMarkup:
		mk.Kind, rows = "reply_keyboard", v.Rows
	case *tg.ReplyKeyboardHide:
		mk.Kind = "remove_keyboard"
		return mk
	case *tg.ReplyKeyboardForceReply:
		mk.Kind = "force_reply"
		return mk
	default:
		mk.Kind = "other"
		return mk
	}
	for ri, row := range rows {
		var r []Button
		for ci, b := range row.Buttons {
			btn := convertButton(ri, ci, b)
			r = append(r, btn)
			mk.Buttons = append(mk.Buttons, btn)
		}
		mk.Rows = append(mk.Rows, r)
	}
	return mk
}

// rawButton returns the underlying gotd button at row/col.
func rawButton(rm tg.ReplyMarkupClass, row, col int) (tg.KeyboardButtonClass, bool) {
	var rows []tg.KeyboardButtonRow
	switch v := rm.(type) {
	case *tg.ReplyInlineMarkup:
		rows = v.Rows
	case *tg.ReplyKeyboardMarkup:
		rows = v.Rows
	}
	if row < 0 || row >= len(rows) || col < 0 || col >= len(rows[row].Buttons) {
		return nil, false
	}
	return rows[row].Buttons[col], true
}

// FindButton resolves a button by exact text, by position, or both. Positions
// are zero based. Several matches by text without a position are an error that
// lists the candidates.
func FindButton(mk *Markup, row, col *int, text string) (Button, error) {
	if mk == nil || len(mk.Buttons) == 0 {
		return Button{}, toolerr.New(toolerr.NotFound, "message has no buttons")
	}
	if text == "" && (row == nil || col == nil) {
		return Button{}, toolerr.New(toolerr.InvalidInput, "give either text, or both row and col (zero based)")
	}
	var matches []Button
	for _, b := range mk.Buttons {
		if text != "" && b.Text != text {
			continue
		}
		if row != nil && b.Row != *row {
			continue
		}
		if col != nil && b.Col != *col {
			continue
		}
		matches = append(matches, b)
	}
	switch len(matches) {
	case 0:
		return Button{}, toolerr.New(toolerr.NotFound, "no button matches (text must match exactly; row/col are zero based)")
	case 1:
		return matches[0], nil
	}
	var pos []string
	for _, m := range matches {
		pos = append(pos, "("+itoa(int64(m.Row))+","+itoa(int64(m.Col))+")")
	}
	return Button{}, toolerr.New(toolerr.InvalidInput, "%d buttons have this text at %s; also pass row and col", len(matches), strings.Join(pos, " "))
}

// mapRPCError converts a Telegram error to a structured one without echoing
// anything but the error type.
func mapRPCError(err error, what string) error {
	if err == nil {
		return nil
	}
	var te *toolerr.Error
	if errors.As(err, &te) {
		return te
	}
	if rpcErr, ok := tgerr.As(err); ok {
		switch rpcErr.Type {
		case "USERNAME_NOT_OCCUPIED", "USERNAME_INVALID", "PEER_ID_INVALID", "MSG_ID_INVALID", "CHANNEL_INVALID", "INVITE_HASH_EXPIRED", "INVITE_HASH_INVALID":
			return toolerr.New(toolerr.NotFound, "%s not found (%s)", what, rpcErr.Type)
		}
		return toolerr.New(toolerr.Telegram, "Telegram rejected the request: %s", rpcErr.Type)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return toolerr.New(toolerr.Timeout, "cancelled or timed out")
	}
	return toolerr.New(toolerr.Telegram, "request to Telegram failed")
}
