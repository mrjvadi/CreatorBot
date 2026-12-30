package botui

import "github.com/mrjvadi/platform-sdk-go/botkit"

// Messages are the bot-level texts for botkit.Config.
func Messages() botkit.Messages {
	return botkit.Messages{Expired: t("ads.fail.expired"), Slow: t("ads.fail.slow")}
}
