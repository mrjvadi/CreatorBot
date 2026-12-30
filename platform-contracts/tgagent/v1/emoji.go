package tgagentv1

// CallerEmojiSearch is the caller of the platform's emoji search. It may run the
// emoji search tools only, and may leave Account empty: the daemon then takes an
// account whose policy lists this caller. No account lists it until the owner
// adds it.
const CallerEmojiSearch = "emoji-search"

// EmojiSearchTool reports whether CallerEmojiSearch may run the tool.
func EmojiSearchTool(tool string) bool {
	switch tool {
	case "search_emoji_sets", "search_custom_emoji", "featured_emoji_sets":
		return true
	}
	return false
}
