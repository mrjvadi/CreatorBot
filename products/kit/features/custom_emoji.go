package features

import "github.com/mrjvadi/products/kit/lang"

// CustomEmojiKey is the switch of the animated emoji pack (botkit/emoji).
const CustomEmojiKey = "custom_emoji"

// CustomEmoji is that switch, the same in every bot, on by default. group is
// the product's own section of the features page. The process needs
// run.CustomEmoji for it to do anything.
func CustomEmoji(group string) Feature {
	words := lang.Kit().Printer(lang.Default)
	return Feature{Key: CustomEmojiKey, Group: group, Default: true,
		Fa: words.T("feature.custom_emoji"), HelpFa: words.T("feature.custom_emoji.help")}
}
