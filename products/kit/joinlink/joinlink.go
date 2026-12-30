// Package joinlink decides the link a forced-join channel shows: the bot makes
// it (source "bot") or the admin gives it (source "own"). The same rules serve
// every product that asks people to join something.
//
// Change either answers the link to store or an error; on an error the caller
// keeps what it has, so a refusal or a Telegram failure never loses a link.
package joinlink

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Source is who provides a channel's link.
type Source string

// The two sources.
const (
	Bot Source = "bot"
	Own Source = "own"
)

// Valid reports whether s is one of the two sources.
func (s Source) Valid() bool { return s == Bot || s == Own }

var (
	// ErrBadSource is a source that is neither "bot" nor "own".
	ErrBadSource = errors.New("joinlink: unknown source")
	// ErrLinkRequired: the admin chose their own link and gave none.
	ErrLinkRequired = errors.New("joinlink: a link is required")
	// ErrNotTelegramLink: the link is not an https://t.me/ address to join by.
	ErrNotTelegramLink = errors.New("joinlink: not an https://t.me/ join link")
	// ErrOtherChat: the link names a username that is not this chat's.
	ErrOtherChat = errors.New("joinlink: the link is for another chat")
	// ErrNoInviteRight: the bot may not invite, and the chat has no public
	// address that would do instead.
	ErrNoInviteRight = errors.New("joinlink: the bot may not invite in this chat")
	// ErrTelegram: Telegram gave no usable link.
	ErrTelegram = errors.New("joinlink: telegram made no link")
)

// Code is the short machine code a panel translates, "" for any other error.
func Code(err error) string {
	for _, c := range []struct {
		err  error
		code string
	}{{ErrBadSource, "bad_source"}, {ErrLinkRequired, "link_required"}, {ErrNotTelegramLink, "bad_link"},
		{ErrOtherChat, "other_chat"}, {ErrNoInviteRight, "no_invite_right"}, {ErrTelegram, "telegram_link"}} {
		if errors.Is(err, c.err) {
			return c.code
		}
	}
	return ""
}

// Maker creates invite links; *tg.Client implements it.
type Maker interface {
	CreateChatInviteLink(ctx context.Context, chatID int64, o tg.InviteLinkOpts) (tg.ChatInviteLink, error)
}

// Chat is what is known about the channel.
type Chat struct {
	ID int64
	// Username is the public @name without @, "" for a private chat or one
	// that could not be read.
	Username string
	// CanInvite: the bot is an admin there with the right to invite users.
	CanInvite bool
}

// State is what a product stores for a channel.
type State struct {
	Source Source
	URL    string
}

// Want is what the admin asked for.
type Want struct {
	Source Source
	// URL is the admin's own link; ignored for Bot.
	URL string
	// Renew makes a new link for a channel already on Bot.
	Renew bool
	// Name and CreatesJoinRequest are those of a link the bot makes.
	Name               string
	CreatesJoinRequest bool
}

// Result is the state to store.
type Result struct {
	State
	// Public: the bot may not invite, so the chat's public address stands in.
	// The admin must be told.
	Public bool
}

// Change applies want to the current state (the zero State for a new channel).
// Asking again for what is already stored keeps it untouched, so a row written
// before these rules stays as it is until somebody changes it.
func Change(ctx context.Context, m Maker, chat Chat, cur State, want Want) (Result, error) {
	switch want.Source {
	case Own:
		return own(chat, cur, want)
	case Bot:
		if cur.Source == Bot && !want.Renew {
			return Result{State: cur}, nil
		}
		return Make(ctx, m, chat, want)
	}
	return Result{}, fmt.Errorf("%w: %q", ErrBadSource, want.Source)
}

func own(chat Chat, cur State, want Want) (Result, error) {
	link := strings.TrimSpace(want.URL)
	if cur.Source == Own && link == cur.URL {
		return Result{State: cur}, nil
	}
	link, err := CheckOwn(link, chat.Username)
	if err != nil {
		return Result{}, err
	}
	return Result{State: State{Own, link}}, nil
}

// Make is the bot's link for a chat: a new invite link when it may invite,
// else the public address of a public chat. A chat whose link must ask for
// approval has no stand-in.
func Make(ctx context.Context, m Maker, chat Chat, want Want) (Result, error) {
	if !chat.CanInvite {
		if chat.Username == "" || want.CreatesJoinRequest {
			return Result{}, ErrNoInviteRight
		}
		return Result{State: State{Bot, PublicURL(chat.Username)}, Public: true}, nil
	}
	l, err := m.CreateChatInviteLink(ctx, chat.ID, tg.InviteLinkOpts{Name: want.Name, CreatesJoinRequest: want.CreatesJoinRequest})
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrTelegram, err)
	}
	if !strings.HasPrefix(l.InviteLink, "https://") {
		return Result{}, fmt.Errorf("%w: the link is not https", ErrTelegram)
	}
	return Result{State: State{Bot, l.InviteLink}}, nil
}

// PublicURL is the address of a public chat, "" without a username.
func PublicURL(username string) string {
	if username == "" {
		return ""
	}
	return "https://t.me/" + username
}
