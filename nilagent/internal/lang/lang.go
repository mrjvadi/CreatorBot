// Package lang is the agent's own words.
package lang

import (
	"embed"
	"log/slog"

	"github.com/mrjvadi/products/kit/lang"
)

//go:embed *.json
var files embed.FS

// New reads the kit's catalogues and these.
func New(log *slog.Logger) (*lang.Bundle, error) { return lang.New(log, files) }
