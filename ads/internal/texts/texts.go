// Package texts holds every word adsbot and adsd's notices say, in one
// catalogue (lang/fa.json). Values are plain text: a caller that puts them
// into markup escapes them.
package texts

import (
	"embed"
	"log/slog"
	"sync"

	kitlang "github.com/mrjvadi/products/kit/lang"
)

//go:embed lang/*.json
var files embed.FS

// V is the named values of a message.
type V = kitlang.V

var persian = sync.OnceValue(func() kitlang.Printer { //nolint:gochecknoglobals // the embedded file never changes
	b, err := kitlang.New(slog.Default(), files)
	if err != nil {
		panic(err) // the embedded file is wrong: every test of the bot fails
	}
	return b.Printer(kitlang.Default)
})

// T is the message of key with its values filled in.
func T(key string, values ...V) string { return persian().T(key, values...) }
