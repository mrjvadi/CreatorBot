package store

import "github.com/mrjvadi/products/kit/bottext"

// Buttons is what the operator arranged on the bot's fixed menus.
func (s *Store) Buttons() *bottext.PGStore { return bottext.NewPGStore(s.pool) }
