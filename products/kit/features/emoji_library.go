package features

import "github.com/mrjvadi/products/kit/lang"

// EmojiLibraryKey is the switch of the custom emoji library (kit/emojilib).
const EmojiLibraryKey = "emoji_library"

// EmojiLibrary is that switch, the same in every bot, on by default. group is
// the product's own section of the features page. Off: nothing is captured,
// added or searched; what was already placed in texts stays.
func EmojiLibrary(group string) Feature {
	words := lang.Kit().Printer(lang.Default)
	return Feature{Key: EmojiLibraryKey, Group: group, Default: true,
		Fa: words.T("feature.emoji_library"), HelpFa: words.T("feature.emoji_library.help")}
}

// Emoji is the two emoji switches of a bot, in its section whose name has the
// message key groupMsg: the platform's pack, and the owner's own library.
func Emoji(groupMsg string) (custom, library Feature) {
	custom, library = CustomEmoji(""), EmojiLibrary("")
	custom.GroupMsg, library.GroupMsg = groupMsg, groupMsg
	return custom, library
}
