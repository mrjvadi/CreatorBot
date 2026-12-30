package features

import (
	"slices"

	"github.com/mrjvadi/products/kit/lang"
)

// In is c in the language of code, its words read from the catalogues of b
// (fallback as for any message). In Persian a declared word wins and an empty
// one is read; in another language the catalogue wins and the declared word is
// the last resort.
func (c Catalogue) In(b *lang.Bundle, code string) Catalogue {
	word := func(declared, key string) string {
		if code == lang.Default && declared != "" {
			return declared
		}
		if s, ok := b.Find(code, key); ok {
			return s
		}
		return declared
	}
	out := slices.Clone(c)
	for i, f := range out {
		key := "feature." + f.Key
		f.Fa = word(f.Fa, key)
		f.HelpFa = word(f.HelpFa, key+".help")
		f.Warn = word(f.Warn, key+".warn")
		if f.GroupMsg != "" {
			f.Group = word(f.Group, f.GroupMsg)
		}
		out[i] = f
	}
	return out
}
