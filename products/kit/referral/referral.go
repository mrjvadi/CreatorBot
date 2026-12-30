// Package referral is the invitation reward of a shop: the invitation link,
// who invited whom, the share of every completed purchase paid into the
// inviter's wallet (once per order, taken back when the order is refunded) and
// the panel routes. A product keeps the tables (see Schema) and says when a
// purchase is complete.
//
// A product adopts it in a few lines:
//
//	ref := referral.New(referral.Config{DB: pool, NameColumn: "tg_username"})
//	// /start: the inviter is stored only by the statement that creates the user
//	insert into users (telegram_id, invited_by) values ($1, `+referral.InviterSQL(1, 2)+`) on conflict ...
//	// in the transaction that completes a purchase
//	err := ref.Reward(ctx, tx, referral.Purchase{Order: orderID, Buyer: user, Paid: amount, Currency: "IRT"})
//	// in the transaction that refunds it
//	err = ref.Reverse(ctx, tx, orderID)
//	// bot
//	link := referral.Link(botUsername, user)
//	// panel
//	referral.HTTP{Program: ref, ...}.Register(mux)
package referral

import (
	"fmt"
	"strconv"
	"strings"
)

// Schema is the shape a product's migration gives its tables.
//
//	users            (instance_id, telegram_id bigint, invited_by bigint null check (invited_by <> telegram_id))
//	referral_rewards (instance_id, order_id, inviter_id, invitee_id bigint, amount_minor bigint > 0, currency text,
//	                  created_at, reversed_at null, reversed_minor bigint, primary key (instance_id, order_id))
//	settings         (instance_id, key, value)
//	and kit/wallet's tables
//
// order_id is whatever identifies the product's order (bigint or text).
const Schema = "users.invited_by, referral_rewards"

// Settings keys and bounds.
const (
	KeyOn      = "referral_on"
	KeyPercent = "referral_percent"
	MaxPercent = 50
)

// Settings is the owner's choice.
type Settings struct {
	Enabled bool
	Percent int
}

// Active: switched on with a share above zero.
func (s Settings) Active() bool { return s.Enabled && s.Percent > 0 }

// Parse reads the stored rows; a value out of bounds is off.
func Parse(rows map[string]string) Settings {
	s := Settings{Enabled: rows[KeyOn] == "1"}
	if n, err := strconv.Atoi(rows[KeyPercent]); err == nil && n >= 0 && n <= MaxPercent {
		s.Percent = n
	}
	return s
}

// InviterSQL is the invited_by value of a new user row: null unless the inviter
// is already a user of this bot and is somebody else. user and inviter are the
// numbers of the statement's parameters that hold the two ids.
func InviterSQL(user, inviter int) string {
	return fmt.Sprintf(`(select telegram_id from users where telegram_id = $%d::bigint and telegram_id <> $%d::bigint)`, inviter, user)
}

// Prefix starts the start-link payload of an invitation.
const Prefix = "ref_"

// ParsePayload reads «ref_<id>».
func ParsePayload(payload string) (int64, bool) {
	raw, ok := strings.CutPrefix(payload, Prefix)
	if !ok || raw == "" || strings.Trim(raw, "0123456789") != "" {
		return 0, false
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	return id, err == nil && id > 0
}

// InviterOf reads «/start ref_<id>»; 0 when the message is not that.
func InviterOf(text string) int64 {
	f := strings.Fields(text)
	if len(f) != 2 || !strings.HasPrefix(f[0], "/start") {
		return 0
	}
	id, _ := ParsePayload(f[1])
	return id
}

// Link is a user's invitation link.
func Link(bot string, user int64) string {
	return "https://t.me/" + bot + "?start=" + Prefix + strconv.FormatInt(user, 10)
}
