package payments

import (
	"embed"
	"io/fs"

	"github.com/mrjvadi/products/kit/features"
	"github.com/mrjvadi/products/kit/lang"
)

//go:embed locales/*.json
var locales embed.FS

// Locales is the engine's texts, a source for lang.New. The gateways' own
// (drivers.Locales, with every pay.held.*) is a second one.
func Locales() fs.FS {
	sub, err := fs.Sub(locales, "locales")
	if err != nil {
		panic(err) // the embedded folder is missing: the build is wrong
	}
	return sub
}

// Features are the switches of the new capabilities, all off by default. group
// is the product's section of the features page. words is a bundle that holds
// Locales.
func Features(words *lang.Bundle, group string) []features.Feature {
	fa := words.Printer(lang.Default)
	var out []features.Feature
	for _, k := range []string{FeatureOnline, FeatureSMS, FeatureAuto} {
		out = append(out, features.Feature{Key: k, Group: group, GroupMsg: "feature.group.payments",
			Fa: fa.T("feature." + k), HelpFa: fa.T("feature." + k + ".help")})
	}
	return out
}
