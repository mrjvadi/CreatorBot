// Package lang is the languages of the bots: the list, the message catalogues,
// lookup with named values and CLDR plurals, dates and numbers, the bot's
// language and each user's choice.
//
// # Files
//
// One JSON file per language, named by its code, embedded with embed.FS:
//
//	{"meta": {…},                      // only in the kit's own file
//	 "messages": {"order.paid": "مبلغ {amount} رسید.",
//	              "days.left":  {"one": "{count} day left", "other": "{count} days left"}}}
//
// The kit's are in locales/, a product's in its own lang/ directory. Adding a
// language is adding files: locales/<code>.json here (meta and kit messages),
// lang/<code>.json in each product, and webkit/src/i18n/lang/<code>.json with
// webkit/src/i18n/<code>/*.ts for the panel. A missing translation is read from
// English, then Persian, and logged once.
//
// # Adopting it in a product
//
// The default words are rewritten on the way (rules/22-bot-ux.md §11); what a
// bot owner edited stays byte for byte, and keys, callback data, value names
// and Required values do not change. Do the steps in order; the product's tests
// stay green after each.
//
//  1. Record today's words: a test that renders every declared text, button and
//     notice with fixed values into a file. It is the "before" column of the
//     hand-over, and proves that a stored owner text renders the same after.
//  2. Add <product>/internal/lang/{fa.json,en.json} with `//go:embed *.json`
//     and build one bundle: lang.New(log, files).
//  3. In cmd: bot, err := lang.NewBot(ctx, bundle, store, lang.BotOptions{
//     Env: os.Getenv("BOT_LANG"), Changed: refreshCommands}). The store's
//     Settings and SetSetting are all it needs; share this one Bot.
//  4. botcopy.New(…, botcopy.Options{Lang: bot}) (a bare bottext.New takes
//     Options.Catalogue and Options.Language).
//  5. Move each declaration's words into the files, rewritten: "text.<key>",
//     "text.<key>.title", "text.<key>.when", "button.<key>", "var.<name>.label",
//     "var.<name>.sample" (Text.Msg and Button.Msg name another message), and
//     leave the Go fields empty. Write English by meaning. Give the main button
//     of a screen Button.Style and mark confirmations Screen.Confirm.
//  6. Replace every other user-facing literal with bot.Printer(ctx).T(key, V),
//     and the fa.* formatting with the Printer's methods. A message is one
//     whole sentence; never join pieces. Messages between bots are error codes.
//  7. Reply keyboards: recognise a press with words.Match, Is or Which, never
//     by comparing with a literal. A rewritten button label keeps its old ones
//     in "button.<key>.was", one per line, in each language that had it.
//  8. Commands: bot.SetCommands(ctx, client, perUser, []lang.Command{…}) at
//     start and from Changed.
//  9. Panel: bot.Routes(mux, lang.Access{…}); the texts page gets its language
//     selector by itself. Add the language select to the settings page, and
//     call useT().suggestLang(botLang) so the panel starts in it.
//  10. Optional per-user choice: a migration with UsersSQL, lang.PGUsers, the
//     feature lang.UserFeature (Default false) in the catalogue, /lang and a
//     button; put lang.With(ctx, bot.For(ctx, users, on, user)) at the top of
//     every update, give botcopy.Options.LangOf the same For, and use it for
//     every broadcast recipient.
//  11. Tests: bundle.Check() == nil, bottext.CheckLanguages(registry, bundle)
//     == nil and bottext.Review(registry, bundle, exceptions) empty, where
//     exceptions is the embedded copy-exceptions.txt beside the catalogues
//     ("lang key rule reason" per line). Then lower the module's line with
//     `go run ./cmd/langguard -lower` in devstack.
//  12. Hand over: a before/after table of every text and button, the counts,
//     and screenshots of the main screens. The release is a feature version, so
//     it is not installed on customers' bots by itself.
//
// # Sources
//
//   - CLDR plural rules: https://cldr.unicode.org/index/cldr-spec/plural-rules
//   - golang.org/x/text/feature/plural (already a dependency, so no new library
//     such as go-i18n is needed): https://pkg.go.dev/golang.org/x/text/feature/plural
//   - go-i18n, whose one-file-per-language layout this follows:
//     https://github.com/nicksnyder/go-i18n
//   - How Telegram picks a command list: https://core.telegram.org/bots/api#determining-list-of-commands
package lang
