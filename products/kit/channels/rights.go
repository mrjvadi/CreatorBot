// Package channels is how a bot that is an administrator of channels knows
// which ones it serves: it learns from its own standing changing
// (my_chat_member), keeps the rights it was given, and tells the people who
// run it once when it loses or regains them. What rights a product needs is a
// parameter (Need): the member bot needs to invite, the promo bot to post,
// edit and delete. The package is generic over the product's other columns:
// they live in the product's own tables beside the shared one.
package channels

// Rights is what the bot last saw about itself in a chat. In a channel the
// right to pin is the right to edit messages, so there is no field for it.
type Rights struct {
	InviteUsers   bool
	PostMessages  bool
	EditMessages  bool
	DeleteMessage bool
}

// Need is the set of rights a product cannot work without.
type Need uint8

// The rights a product may need; combine with |.
const (
	NeedInvite Need = 1 << iota
	NeedPost
	NeedEdit
	NeedDelete
)

// Reasons a channel is lost.
const (
	ReasonRemoved       = "removed"
	ReasonNotAdmin      = "not_admin"
	ReasonNoInviteRight = "no_invite_right"
	ReasonNoPostRight   = "no_post_right"
	ReasonNoEditRight   = "no_edit_right"
	ReasonNoDeleteRight = "no_delete_right"
)

// Standing is what the bot's own chat membership means for serving a channel.
type Standing struct {
	OK     bool
	Reason string // Reason* when not OK
}

// Missing lists the reasons of the needed rights r lacks, in a fixed order.
func Missing(r Rights, need Need) []string {
	var out []string
	for _, c := range []struct {
		bit    Need
		has    bool
		reason string
	}{
		{NeedInvite, r.InviteUsers, ReasonNoInviteRight},
		{NeedPost, r.PostMessages, ReasonNoPostRight},
		{NeedEdit, r.EditMessages, ReasonNoEditRight},
		{NeedDelete, r.DeleteMessage, ReasonNoDeleteRight},
	} {
		if need&c.bit != 0 && !c.has {
			out = append(out, c.reason)
		}
	}
	return out
}

// StandingOf judges the bot's own status in a chat: it must be an
// administrator (or the creator, who holds every right) with every right the
// product needs. Reason names the first right that is missing.
func StandingOf(status string, r Rights, need Need) Standing {
	switch status {
	case "creator":
		return Standing{OK: true}
	case "administrator":
		if miss := Missing(r, need); len(miss) > 0 {
			return Standing{Reason: miss[0]}
		}
		return Standing{OK: true}
	case "left", "kicked":
		return Standing{Reason: ReasonRemoved}
	}
	return Standing{Reason: ReasonNotAdmin}
}
