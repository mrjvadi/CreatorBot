// Command botshots draws bot screens as pictures of a phone chat, so a screen
// can be looked at without Telegram. See README.md.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Button is one inline button. Kind is callback, url or copy.
type Button struct {
	Text  string `json:"text"`
	Style string `json:"style"`
	Kind  string `json:"kind"`
}

// Screen is one message: its sendMessage form, its rich form and its buttons.
type Screen struct {
	Name string     `json:"name"`
	HTML string     `json:"html"`
	Rich string     `json:"rich"`
	Rows [][]Button `json:"rows"`
}

// Bot is one input file.
type Bot struct {
	Bot     string   `json:"bot"`
	Screens []Screen `json:"screens"`
}

type options struct {
	out, chrome   string
	perPage       int
	scale         float64
	modes, themes []string
}

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "botshots:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("botshots", flag.ContinueOnError)
	var o options
	fs.StringVar(&o.out, "out", "botshots-out", "folder for the pictures")
	fs.StringVar(&o.chrome, "chrome", "google-chrome", "Chrome or Chromium binary")
	fs.IntVar(&o.perPage, "per", 4, "phones in one picture")
	fs.Float64Var(&o.scale, "scale", 1.5, "pixels per CSS pixel")
	mode := fs.String("mode", "both", "plain, rich or both")
	theme := fs.String("theme", "both", "light, dark or both")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var err error
	if o.modes, err = choose(*mode, "plain", "rich"); err != nil {
		return err
	}
	if o.themes, err = choose(*theme, "light", "dark"); err != nil {
		return err
	}
	if fs.NArg() == 0 || o.perPage < 1 {
		return errors.New("usage: botshots [flags] <bot.json> [more.json]")
	}
	if err := os.MkdirAll(o.out, 0o755); err != nil {
		return fmt.Errorf("making %s: %w", o.out, err)
	}
	for _, file := range fs.Args() {
		if err := drawFile(ctx, o, file); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
	}
	return nil
}

func choose(value, a, b string) ([]string, error) {
	switch value {
	case "both":
		return []string{a, b}, nil
	case a, b:
		return []string{value}, nil
	}
	return nil, fmt.Errorf("%q is none of %s, %s, both", value, a, b)
}

func load(file string) (Bot, error) {
	var bot Bot
	raw, err := os.ReadFile(file)
	if err != nil {
		return bot, err
	}
	if err := json.Unmarshal(raw, &bot); err != nil {
		return bot, fmt.Errorf("reading the JSON: %w", err)
	}
	if len(bot.Screens) == 0 {
		return bot, errors.New("no screens")
	}
	return bot, nil
}

func drawFile(ctx context.Context, o options, file string) error {
	bot, err := load(file)
	if err != nil {
		return err
	}
	name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	for _, mode := range o.modes {
		for _, theme := range o.themes {
			for i := 0; i*o.perPage < len(bot.Screens); i++ {
				part := bot.Screens[i*o.perPage : min((i+1)*o.perPage, len(bot.Screens))]
				png := filepath.Join(o.out, fmt.Sprintf("%s-%s-%s-%d.png", name, mode, theme, i+1))
				page, err := render(bot.Bot, part, mode, theme)
				if err != nil {
					return err
				}
				if err := shoot(ctx, o, page, pageWidth(len(part)), png); err != nil {
					return fmt.Errorf("drawing %s: %w", png, err)
				}
				fmt.Println(png)
			}
		}
	}
	return nil
}

// chrome runs a headless browser that can reach no host.
func chrome(ctx context.Context, o options, profile string, args ...string) ([]byte, error) {
	all := append([]string{"--headless=new", "--disable-gpu", "--hide-scrollbars", "--no-first-run",
		"--user-data-dir=" + profile, "--host-resolver-rules=MAP * ~NOTFOUND",
		"--disable-background-networking", "--virtual-time-budget=3000"}, args...)
	ctx, cancel := context.WithTimeout(ctx, chromeTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, o.chrome, all...).Output() //nolint:gosec // a local tool runs the browser its user names
	if err != nil {
		return nil, fmt.Errorf("running %s: %w", o.chrome, err)
	}
	return out, nil
}
