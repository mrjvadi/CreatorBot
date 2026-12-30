package watch

import "github.com/mrjvadi/platform-sdk-go/tg"

// Statuses of a chat member, as Telegram names them.
const (
	statusCreator       = "creator"
	statusAdministrator = "administrator"
	statusMember        = "member"
	statusRestricted    = "restricted"
)

// deletedName is the first name Telegram gives a deleted account.
const deletedName = "Deleted Account"

func isGroup(c tg.Chat) bool { return c.Type == "group" || c.Type == "supergroup" }

func deleted(u tg.User) bool { return u.FirstName == deletedName }

func isAdmin(m tg.ChatMember) bool {
	return m.Status == statusAdministrator || m.Status == statusCreator
}

// present reports whether the user is in the chat at all.
func present(m tg.ChatMember) bool {
	switch m.Status {
	case statusCreator, statusAdministrator, statusMember:
		return true
	case statusRestricted:
		return m.IsMember == nil || *m.IsMember
	}
	return false
}

// isService reports a join or leave message, which carries no content.
func isService(m *tg.Message) bool { return len(m.NewChatMembers) > 0 || m.LeftChatMember != nil }

// Allowed lists the updates the group watcher asks Telegram for.
func Allowed() []string {
	return []string{tg.UpdateMessage, tg.UpdateCallbackQuery, tg.UpdateMyChatMember, tg.UpdateChatMember}
}
