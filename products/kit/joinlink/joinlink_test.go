package joinlink_test

import (
	"context"
	"errors"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/joinlink"
)

type maker struct {
	calls []tg.InviteLinkOpts
	err   error
}

func (m *maker) CreateChatInviteLink(_ context.Context, _ int64, o tg.InviteLinkOpts) (tg.ChatInviteLink, error) {
	m.calls = append(m.calls, o)
	return tg.ChatInviteLink{InviteLink: "https://t.me/+made00"}, m.err
}

var (
	public  = joinlink.Chat{ID: -1, Username: "newsroom"}
	private = joinlink.Chat{ID: -2}
)

func inviting(c joinlink.Chat) joinlink.Chat { c.CanInvite = true; return c }

func TestTheBotsLinkNeedsTheInviteRightUnlessTheChatIsPublic(t *testing.T) {
	for name, c := range map[string]struct {
		chat   joinlink.Chat
		ask    bool
		url    string
		public bool
		err    error
	}{
		"public, may invite":            {chat: inviting(public), url: "https://t.me/+made00"},
		"private, may invite":           {chat: inviting(private), url: "https://t.me/+made00"},
		"public, may not":               {chat: public, url: "https://t.me/newsroom", public: true},
		"private, may not":              {chat: private, err: joinlink.ErrNoInviteRight},
		"public, may not, with request": {chat: public, ask: true, err: joinlink.ErrNoInviteRight},
		"request link":                  {chat: inviting(private), ask: true, url: "https://t.me/+made00"},
	} {
		m := &maker{}
		r, err := joinlink.Change(t.Context(), m, c.chat, joinlink.State{}, joinlink.Want{Source: joinlink.Bot, CreatesJoinRequest: c.ask, Name: "n"})
		if !errors.Is(err, c.err) || r.URL != c.url || r.Public != c.public {
			t.Errorf("%s: %+v %v", name, r, err)
		}
		if c.chat.CanInvite && (len(m.calls) != 1 || m.calls[0].CreatesJoinRequest != c.ask || m.calls[0].Name != "n") ||
			!c.chat.CanInvite && len(m.calls) != 0 {
			t.Errorf("%s: telegram calls %+v", name, m.calls)
		}
	}
}

func TestAnOwnLinkMustBeATelegramJoinLinkOfThisChat(t *testing.T) {
	for link, want := range map[string]error{
		"https://t.me/+AbC_d-12345":          nil,
		"https://t.me/joinchat/AbCd12345":    nil,
		"https://t.me/NewsRoom":              nil,
		"https://t.me/newsroom/15":           nil,
		"":                                   joinlink.ErrLinkRequired,
		"http://t.me/+AbCd12345":             joinlink.ErrNotTelegramLink,
		"tg://join?invite=AbCd":              joinlink.ErrNotTelegramLink,
		"t.me/+AbCd12345":                    joinlink.ErrNotTelegramLink,
		"https://telegram.me/newsroom":       joinlink.ErrNotTelegramLink,
		"https://t.me.evil.example/newsroom": joinlink.ErrNotTelegramLink,
		"https://evil@t.me/newsroom":         joinlink.ErrNotTelegramLink,
		"https://t.me:8443/newsroom":         joinlink.ErrNotTelegramLink,
		"https://t.me/":                      joinlink.ErrNotTelegramLink,
		"https://t.me/+989121234567":         joinlink.ErrNotTelegramLink,
		"https://t.me/addlist/AbCd12345":     joinlink.ErrNotTelegramLink,
		"https://t.me/share/url?url=x":       joinlink.ErrNotTelegramLink,
		"https://t.me/othernews":             joinlink.ErrOtherChat,
		"https://t.me/othernews/3":           joinlink.ErrOtherChat,
	} {
		r, err := joinlink.Change(t.Context(), &maker{}, public, joinlink.State{}, joinlink.Want{Source: joinlink.Own, URL: link})
		if !errors.Is(err, want) || want == nil && r.URL != link || want != nil && r.URL != "" {
			t.Errorf("%q: %+v %v", link, r, err)
		}
	}
	if _, err := joinlink.CheckOwn("https://t.me/newsroom", ""); !errors.Is(err, joinlink.ErrOtherChat) {
		t.Fatal("a username link is never a private chat's", err)
	}
}

func TestSwitchingBothWaysAndKeepingWhatIsStored(t *testing.T) {
	m := &maker{}
	chat := inviting(private)
	own := joinlink.State{Source: joinlink.Own, URL: "https://t.me/+mine12345"}
	legacy := joinlink.State{Source: joinlink.Own, URL: "http://example.org/old"}
	for name, c := range map[string]struct {
		cur  joinlink.State
		want joinlink.Want
		got  joinlink.State
		err  error
	}{
		"own to bot makes one":     {cur: own, want: joinlink.Want{Source: joinlink.Bot}, got: joinlink.State{Source: joinlink.Bot, URL: "https://t.me/+made00"}},
		"bot stays":                {cur: joinlink.State{Source: joinlink.Bot, URL: "u"}, want: joinlink.Want{Source: joinlink.Bot}, got: joinlink.State{Source: joinlink.Bot, URL: "u"}},
		"bot renewed":              {cur: joinlink.State{Source: joinlink.Bot, URL: "u"}, want: joinlink.Want{Source: joinlink.Bot, Renew: true}, got: joinlink.State{Source: joinlink.Bot, URL: "https://t.me/+made00"}},
		"bot to own needs a link":  {cur: joinlink.State{Source: joinlink.Bot, URL: "u"}, want: joinlink.Want{Source: joinlink.Own}, err: joinlink.ErrLinkRequired},
		"bot to own":               {cur: joinlink.State{Source: joinlink.Bot, URL: "u"}, want: joinlink.Want{Source: joinlink.Own, URL: own.URL}, got: own},
		"old row untouched":        {cur: legacy, want: joinlink.Want{Source: joinlink.Own, URL: legacy.URL}, got: legacy},
		"old empty row untouched":  {cur: joinlink.State{Source: joinlink.Own}, want: joinlink.Want{Source: joinlink.Own}, got: joinlink.State{Source: joinlink.Own}},
		"own cannot be emptied":    {cur: own, want: joinlink.Want{Source: joinlink.Own}, err: joinlink.ErrLinkRequired},
		"a source nobody declared": {cur: own, want: joinlink.Want{Source: "x"}, err: joinlink.ErrBadSource},
	} {
		r, err := joinlink.Change(t.Context(), m, chat, c.cur, c.want)
		if !errors.Is(err, c.err) || r.State != c.got {
			t.Errorf("%s: %+v %v", name, r, err)
		}
	}
}

func TestATelegramFailureGivesNoLinkToStore(t *testing.T) {
	r, err := joinlink.Change(t.Context(), &maker{err: errors.New("flood")}, inviting(public),
		joinlink.State{Source: joinlink.Own, URL: "https://t.me/newsroom"}, joinlink.Want{Source: joinlink.Bot})
	if !errors.Is(err, joinlink.ErrTelegram) || r.URL != "" || joinlink.Code(err) != "telegram_link" {
		t.Fatal(r, err)
	}
}
