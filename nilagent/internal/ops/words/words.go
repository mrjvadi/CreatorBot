// Package words is what the broker says. Every text the owner reads about the
// platform is made here from the services' records, never by a model.
package words

import (
	"embed"
	"log/slog"

	"github.com/mrjvadi/products/kit/lang"
)

//go:embed *.json
var files embed.FS

// New reads the kit's catalogues and these.
func New(log *slog.Logger) (*lang.Bundle, error) { return lang.New(log, files) }
