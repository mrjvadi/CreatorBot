package botkit_test

import (
	"context"
	"os"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/redisx"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

// A bot in about twenty lines: a menu, a confirm button whose payload lives
// server side, and graceful shutdown. (Compiled, not run.)
func Example() {
	ctx := context.Background()
	rdb, _ := redisx.Open(ctx, os.Getenv("REDIS_URL"), "walletbot")
	api, _ := tg.New(os.Getenv("BOT_TOKEN"))
	r := botkit.NewRouter().
		Command("start", func(c *botkit.Ctx) error {
			return c.Reply("سلام <b>"+botkit.Esc(c.Message.From.FirstName)+"</b>",
				botkit.NewKb().Row(botkit.Btn("برداشت", "wd:ask")))
		}).
		Callback("wd:ask", func(c *botkit.Ctx) error {
			data, err := c.IssueToken("wd:ok:", "withdraw", map[string]string{"amount": "5"})
			if err != nil {
				return err
			}
			return c.Edit("5 TON برداشت شود؟", botkit.NewKb().Row(botkit.Btn("تأیید", data)))
		}).
		Callback("wd:ok:", func(c *botkit.Ctx) error {
			red, err := c.RedeemToken() // single use, this user only
			if err != nil {
				return err // ErrExpired -> polite "start over"
			}
			// send red.Key as the command's idempotency key to the daemon
			return c.Edit("انجام شد ("+red.Key[:6]+")", nil)
		})
	bot, _ := botkit.New(botkit.Config{Name: "walletbot", Client: api, Router: r, Store: botkit.NewRedisStore(rdb)})
	_ = bot.Run(ctx) // returns after ctx is cancelled and handlers finish
}
