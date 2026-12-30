package memberlink

import (
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/link"
	"github.com/mrjvadi/products/kit/membership"
	"github.com/mrjvadi/products/kit/secretbox"
)

// Wiring is everything a product's main needs from the ممبر pairing: the hub
// that decides, the pairing store the panel routes write to (writes wake the
// hub), and this bot's identity on the bus.
type Wiring struct {
	Hub   *Hub
	Links link.Store
	Self  link.Self
}

// WireOptions is what Wire needs from the product.
type WireOptions struct {
	// Instance and Product name this bot on the bus.
	Instance, Product string
	// Username is the bot's current @username.
	Username func() string
	// Pool is the product's own tenant pool (the table is bot_links).
	Pool *pgxpool.Pool
	Box  *secretbox.Box
	// Bus is the platform bus; nil when the product runs without it, and then
	// no ممبر can be asked.
	Bus   link.Bus
	Cache membership.Cache
	Own   membership.Own
	// SelfID is the bot's own Telegram id.
	SelfID int64
	Log    *slog.Logger
}

// Wire builds the pairing store, the link client and the hub.
func Wire(o WireOptions) *Wiring {
	self := link.Self{Address: link.AddressOf(o.Instance), Product: o.Product, Username: o.Username}
	links := link.NewPGStore(o.Pool, o.Box)
	var caller membership.Caller
	if o.Bus != nil {
		caller = link.NewClient(o.Bus, self, links, o.Log)
	}
	hub := New(Config{Pairs: links, Caller: caller, Cache: o.Cache, Own: o.Own, SelfID: o.SelfID, Log: o.Log})
	return &Wiring{Hub: hub, Links: hub.Watch(links), Self: self}
}
