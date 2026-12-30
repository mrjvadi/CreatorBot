package lang

import (
	"io/fs"
	"sync"
)

// Own is a product's message files laid over the kit's, read when first asked
// for.
type Own struct{ bundle func() *Bundle }

// Embedded reads a product's embedded files. A wrong file panics, so every
// test of the product fails.
func Embedded(files fs.FS) Own {
	return Own{sync.OnceValue(func() *Bundle {
		b, err := New(nil, files)
		if err != nil {
			panic(err)
		}
		return b
	})}
}

// Bundle is the kit's messages and the product's.
func (o Own) Bundle() *Bundle { return o.bundle() }

// FA is the Persian words of key, with their {placeholders} unfilled: what a
// declaration uses as its default. A key no file has is "".
func (o Own) FA(key string) string {
	s, _ := o.bundle().Find(Default, key)
	return s
}
