# botshots

Draws bot screens as pictures of a Telegram phone chat: right to left, light and
dark, quotes, folded sections and coloured inline buttons. It needs a local
Chrome or Chromium and reaches no network.

```sh
cd devstack
go run ./botshots -out /some/folder wallet.json creator.json ads.json
```

Flags: `-mode plain|rich|both`, `-theme light|dark|both`, `-per 4` (phones in one
picture), `-scale 1.5`, `-chrome google-chrome`. Each picture is named
`<file>-<mode>-<theme>-<n>.png` and its path is printed.

One input file per bot:

```json
{"bot":"کیف پول","screens":[{
  "name":"منو",
  "html":"<b>💰 کیف پول</b>",
  "rich":"<h3>💰 کیف پول</h3>",
  "rows":[[{"text":"➕ افزایش موجودی","style":"primary","kind":"callback"}]]
}]}
```

`html` is what `sendMessage` gets and `rich` what `sendRichMessage` gets
(`page.Page`'s `HTML()` and `Rich()`). `style` is `primary`, `success`, `danger`
or empty; `kind` is `callback`, `url` or `copy`.

It is a likeness, not Telegram: fonts, line breaks, table widths and how much of
a folded quote shows differ between apps. A long button label wraps here, while
a phone may cut it short. Custom emoji show as their plain fallback.
