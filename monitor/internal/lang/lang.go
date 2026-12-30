// Package lang is the monitor's words, in Persian and English.
package lang

import (
	"embed"
	"log/slog"

	"github.com/mrjvadi/products/kit/lang"
)

//go:embed *.json
var files embed.FS

// New builds the languages of the monitor.
func New(log *slog.Logger) (*lang.Bundle, error) { return lang.New(log, files) }
