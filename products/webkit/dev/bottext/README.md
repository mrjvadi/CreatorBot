# Texts and buttons: dev harness

The page of `src/bottext` over the real `/api/texts` handlers, with a VPN shop's
declaration kept in memory.

```sh
(cd ../../../kit && go run ./bottext/demo)                      # API on 127.0.0.1:8971
../../../guardian/web/node_modules/.bin/vite --config vite.config.ts   # http://127.0.0.1:5971
```

`roundtrip.mjs` runs the visual editor's own reader and writer on a fake DOM;
`go test ./bottext` in the kit feeds it generated sources and expects each one
back unchanged.

`art.test.mjs` (`node --test art.test.mjs`) checks the drawing of a custom emoji
(`src/emoji/art.ts`): each kind, a failed load, no thumbnail, an unknown id.
