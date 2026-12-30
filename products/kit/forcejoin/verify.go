package forcejoin

import (
	"context"
	"errors"
	"strconv"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/joinlink"
)

// API is what checking and linking a chat needs; *tg.Client implements it.
type API interface {
	GetChat(ctx context.Context, ref string) (tg.Chat, error)
	GetChatMember(ctx context.Context, chatID, userID int64) (tg.ChatMember, error)
	joinlink.Maker
}

// MemberBot is the owner's paired ممبر, which can check a chat this bot cannot;
// memberlink.Hub implements it.
type MemberBot interface {
	Verifiable(ctx context.Context, chat int64) (ok bool, how string)
	Channel(ctx context.Context, chat int64) (linkv1.Channel, bool)
}

// The outcomes of checking a chat, as the codes a panel translates.
const (
	CheckOK          = "ok"
	CheckNotAdmin    = "not_admin"
	CheckNoChat      = "no_chat"
	CheckNotAChat    = "not_a_chat"
	CheckUnknown     = "unknown"
	CheckUnavailable = "unavailable"
)

// Verifier answers whether a lock on a chat can be enforced. A lock nobody can
// check would refuse everybody, so it is never saved.
type Verifier struct {
	API    API // nil: every answer is unavailable
	Member MemberBot
	BotID  int64
}

// Chat is a chat that was found.
type Chat struct {
	ID        int64
	Type      string
	Title     string
	Username  string
	CanInvite bool // this bot itself may make invite links there
}

// Standing checks this bot's own place in chat: a Check code and its membership.
func (v Verifier) Standing(ctx context.Context, chat tg.Chat) (string, tg.ChatMember) {
	if v.API == nil {
		return CheckUnavailable, tg.ChatMember{}
	}
	switch chat.Type {
	case "group", "supergroup", "channel":
	default:
		return CheckNotAChat, tg.ChatMember{}
	}
	m, err := v.API.GetChatMember(ctx, chat.ID, v.BotID)
	if err != nil {
		var api *tg.APIError
		if errors.As(err, &api) && (api.Code == 400 || api.Code == 403 || api.Code == 404) {
			return CheckNotAdmin, tg.ChatMember{}
		}
		return CheckUnknown, tg.ChatMember{}
	}
	if m.Status != "administrator" && m.Status != "creator" {
		return CheckNotAdmin, m
	}
	return CheckOK, m
}

func canInvite(m tg.ChatMember) bool {
	return m.Status == "creator" || m.Status == "administrator" && m.CanInviteUsers
}

func (v Verifier) covered(ctx context.Context, chat int64) bool {
	if v.Member == nil {
		return false
	}
	ok, how := v.Member.Verifiable(ctx, chat)
	return ok && how == "member"
}

// memberChat is a chat only the ممبر can see, named by its number.
func (v Verifier) memberChat(ctx context.Context, ref string) (Chat, bool) {
	id, err := strconv.ParseInt(ref, 10, 64)
	if err != nil || v.Member == nil {
		return Chat{}, false
	}
	c, ok := v.Member.Channel(ctx, id)
	return Chat{ID: c.ChatID, Type: "channel", Title: c.Title, Username: c.Username}, ok
}

// Resolve finds the chat ref names (see ParseRef) and says whether a lock may
// be put on it: this bot is an admin there, or the ممبر covers it.
func (v Verifier) Resolve(ctx context.Context, ref string) (Chat, string) {
	if v.API == nil {
		return Chat{}, CheckUnavailable
	}
	c, err := v.API.GetChat(ctx, ref)
	if err != nil {
		if found, ok := v.memberChat(ctx, ref); ok {
			return found, CheckOK
		}
		return Chat{}, CheckNoChat
	}
	chat := Chat{ID: c.ID, Type: c.Type, Title: c.Title, Username: c.Username}
	res, m := v.Standing(ctx, c)
	if res == CheckOK {
		chat.CanInvite = canInvite(m)
		return chat, res
	}
	if v.covered(ctx, c.ID) {
		return chat, CheckOK
	}
	return Chat{}, res
}

// Check is the live "can this lock still be checked".
func (v Verifier) Check(ctx context.Context, chatID int64) string {
	res := CheckUnavailable
	if v.API != nil {
		c, err := v.API.GetChat(ctx, strconv.FormatInt(chatID, 10))
		if err != nil {
			res = CheckNoChat
		} else {
			res, _ = v.Standing(ctx, c)
		}
	}
	if res != CheckOK && v.covered(ctx, chatID) {
		return CheckOK
	}
	return res
}

// current is what can be known of a stored lock's chat before changing its
// link. read is false when neither the bot nor the ممبر can see it.
func (v Verifier) current(ctx context.Context, chatID int64) (chat joinlink.Chat, read bool) {
	chat.ID = chatID
	ref := strconv.FormatInt(chatID, 10)
	c, err := v.API.GetChat(ctx, ref)
	read = err == nil
	chat.Username = c.Username
	if !read {
		var found Chat
		if found, read = v.memberChat(ctx, ref); read {
			chat.Username = found.Username
		}
	}
	if m, err := v.API.GetChatMember(ctx, chatID, v.BotID); err == nil {
		chat.CanInvite = canInvite(m)
	}
	return chat, read
}

// Why a chat cannot accept join requests in place of membership.
var (
	ErrPublicChat    = Refusal("public_chat")     // nobody has to ask to join it
	ErrNoInviteRight = Refusal("no_invite_right") // Telegram would not report requests
)

// RequestLink checks that this bot itself (a ممبر does not count) will be told
// about join requests of chatID, and makes the link that creates them.
func (v Verifier) RequestLink(ctx context.Context, chatID int64, name string) (string, error) {
	if v.API == nil {
		return "", Refusal(CheckUnavailable)
	}
	c, err := v.API.GetChat(ctx, strconv.FormatInt(chatID, 10))
	if err != nil {
		return "", Refusal(CheckNoChat)
	}
	return v.RequestLinkFor(ctx, c, name)
}

// RequestLinkFor is RequestLink for a chat already read.
func (v Verifier) RequestLinkFor(ctx context.Context, c tg.Chat, name string) (string, error) {
	res, m := v.Standing(ctx, c)
	switch {
	case res != CheckOK:
		return "", Refusal(res)
	case c.Username != "":
		return "", ErrPublicChat
	case !canInvite(m):
		return "", ErrNoInviteRight
	}
	l, err := v.API.CreateChatInviteLink(ctx, c.ID, tg.InviteLinkOpts{Name: name, CreatesJoinRequest: true})
	if err != nil || l.InviteLink == "" {
		return "", joinlink.ErrTelegram
	}
	return l.InviteLink, nil
}
