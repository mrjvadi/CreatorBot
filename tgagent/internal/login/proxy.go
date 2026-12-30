package login

import (
	"github.com/mrjvadi/tgagent/internal/accounts"
	"github.com/mrjvadi/tgagent/internal/home"
)

func readProxy(h home.Home) (string, error) { return accounts.EffectiveProxy(h), nil }
