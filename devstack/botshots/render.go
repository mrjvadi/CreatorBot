package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"regexp"
	"strings"
)

//go:embed page.tmpl
var pageSource string

const (
	phoneWidth = 390
	gap        = 24
)

func pageWidth(phones int) int { return phones*phoneWidth + (phones+1)*gap }

type phone struct {
	Name string
	Body template.HTML
	Rich bool
	Note string
	Rows [][]Button
}

var (
	expandable = regexp.MustCompile(`(?s)<blockquote expandable>(.*?)</blockquote>`)
	customTag  = regexp.MustCompile(`</?tg-emoji[^>]*>`)
	// A quote is its own block on the phone: the line break next to it adds no
	// empty line.
	beforeQuote = regexp.MustCompile(`\n(<blockquote)`)
	afterQuote  = regexp.MustCompile(`(</blockquote>)\n`)
)

// body turns Telegram's markup into what a browser draws the same way. Custom
// emoji show as their plain fallback.
func body(markup string) template.HTML {
	markup = customTag.ReplaceAllString(markup, "")
	markup = beforeQuote.ReplaceAllString(markup, "$1")
	markup = afterQuote.ReplaceAllString(markup, "$1")
	markup = expandable.ReplaceAllString(markup,
		`<blockquote class="folded"><div class="clamp">$1</div><span class="arrow">⌄</span></blockquote>`)
	markup = strings.ReplaceAll(markup, "tg-spoiler>", "s-poiler>")
	return template.HTML(markup) //nolint:gosec // our own bots' text; the page's policy runs no script of it
}

func phoneOf(s Screen, mode string) phone {
	p := phone{Name: s.Name, Body: body(s.HTML), Rows: s.Rows}
	if mode != "rich" {
		return p
	}
	if s.Rich == "" {
		p.Note = "no rich form: plain shown"
		return p
	}
	p.Body, p.Rich = body(s.Rich), true
	return p
}

func render(bot string, screens []Screen, mode, theme string) ([]byte, error) {
	tmpl, err := template.New("page").Parse(pageSource)
	if err != nil {
		return nil, fmt.Errorf("reading the page template: %w", err)
	}
	phones := make([]phone, len(screens))
	for i, s := range screens {
		phones[i] = phoneOf(s, mode)
	}
	var out bytes.Buffer
	err = tmpl.Execute(&out, map[string]any{"Bot": bot, "Initial": string([]rune(bot + "?")[0]),
		"Phones": phones, "Theme": theme, "Mode": mode, "Width": pageWidth(len(phones))})
	return out.Bytes(), err
}
