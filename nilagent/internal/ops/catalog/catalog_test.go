package catalog

import (
	"testing"

	nilopsv1 "github.com/mrjvadi/platform-contracts/nilops/v1"
)

func TestOnlyTheCatalogueWithItsOwnArguments(t *testing.T) {
	for _, c := range []struct {
		name string
		args map[string]string
		ok   bool
	}{
		{"status", nil, true},
		{"status", map[string]string{"x": "1"}, false},
		{"latest", nil, true},
		{"bots", map[string]string{"product": "vpn"}, true},
		{"bots", map[string]string{"product": "vpn%"}, false},
		{"bots", nil, false},
		{"bot", map[string]string{"bot": "My_Shop_Bot"}, true},
		{"bot", map[string]string{"bot": "shop; rm -rf /bot"}, false},
		{"bot", map[string]string{"user": "1"}, false},
		{"bot.restart", map[string]string{"bot": "shopbot", "force": "1"}, false},
		{"user", map[string]string{"user": "123"}, true},
		{"user", map[string]string{"user": "0123"}, false},
		{"user", map[string]string{"user": "-1"}, false},
		{"bot.delete", map[string]string{"bot": "shopbot"}, false},
		{"wallet.refund", nil, false},
		{"", nil, false},
	} {
		a, err := Check(c.name, c.args)
		if (err == nil) != c.ok {
			t.Errorf("%s %v: err %v", c.name, c.args, err)
		}
		if c.ok && (a.Risk == 0 || (a.Risk == Change) != (c.name == nilopsv1.ActionBotRestart)) {
			t.Errorf("%s: risk %d", c.name, a.Risk)
		}
	}
	a, _ := Check("bot", map[string]string{"bot": "ShopBot"})
	if a.Canonical() != `{"bot":"shopbot"}` {
		t.Error(a.Canonical())
	}
}
