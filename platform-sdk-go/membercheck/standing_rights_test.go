package membercheck

import (
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

func myChatMember(chat int64, m tg.ChatMember) tg.ChatMemberUpdated {
	return tg.ChatMemberUpdated{Chat: tg.Chat{ID: chat}, NewChatMember: m}
}

func TestTheInviteRightIsKnownOnlyForAnAdministratorWhoHoldsIt(t *testing.T) {
	c, _ := setup(always("member"), Config{})
	for _, tc := range []struct {
		name string
		m    tg.ChatMember
		want Standing
	}{
		{"admin with the invite right", tg.ChatMember{Status: "administrator", CanInviteUsers: true}, Standing{Known: true, Admin: true, CanInvite: true}},
		{"admin without it", tg.ChatMember{Status: "administrator"}, Standing{Known: true, Admin: true}},
		{"creator holds every right", tg.ChatMember{Status: "creator"}, Standing{Known: true, Admin: true, CanInvite: true}},
		{"plain member", tg.ChatMember{Status: "member", CanInviteUsers: true}, Standing{Known: true}},
		{"removed", tg.ChatMember{Status: "left"}, Standing{Known: true}},
	} {
		c.OnMyChatMember(myChatMember(-5, tc.m))
		if got := c.StandingIn(-5); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
	if got := c.StandingIn(-99); got.Known {
		t.Errorf("an unseen chat is known: %+v", got)
	}
}

func TestInviteChatsCountsOnlyChatsWhereTheBotCanInvite(t *testing.T) {
	c, _ := setup(always("member"), Config{})
	c.OnMyChatMember(myChatMember(-1, tg.ChatMember{Status: "administrator", CanInviteUsers: true}))
	c.OnMyChatMember(myChatMember(-2, tg.ChatMember{Status: "administrator"}))
	c.LearnOwn(-3, tg.ChatMember{Status: "creator"})
	if got := c.InviteChats(); got != 2 {
		t.Fatalf("InviteChats = %d, want 2", got)
	}
}

func TestAChatMemberUpdateKeepsTheInviteRightAlreadyKnown(t *testing.T) {
	c, _ := setup(always("member"), Config{})
	c.OnMyChatMember(myChatMember(-1, tg.ChatMember{Status: "administrator", CanInviteUsers: true}))
	c.OnChatMember(tg.ChatMemberUpdated{Chat: tg.Chat{ID: -1}, Date: 1, NewChatMember: tg.ChatMember{Status: "member", User: tg.User{ID: 9}}})
	if got := c.StandingIn(-1); !got.CanInvite {
		t.Fatalf("the right was forgotten: %+v", got)
	}
}
