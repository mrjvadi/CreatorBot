package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

const chromeTimeout = time.Minute

// minWidth is the narrowest window Chrome lays a page out in.
const minWidth = 500

var heightMark = regexp.MustCompile(`data-height="(\d+)"`)

// shoot writes the page to png, as tall as its content: one run measures it,
// the next takes the picture.
func shoot(ctx context.Context, o options, page []byte, width int, png string) error {
	dir, err := os.MkdirTemp("", "botshots-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	file := filepath.Join(dir, "page.html")
	if err := os.WriteFile(file, page, 0o600); err != nil {
		return err
	}
	target, err := filepath.Abs(png)
	if err != nil {
		return err
	}
	width = max(width, minWidth)
	profile, url := filepath.Join(dir, "profile"), "file://"+file
	dom, err := chrome(ctx, o, profile, fmt.Sprintf("--window-size=%d,900", width), "--dump-dom", url)
	if err != nil {
		return err
	}
	found := heightMark.FindSubmatch(dom)
	if found == nil {
		return errors.New("the page did not report its height")
	}
	height, err := strconv.Atoi(string(found[1]))
	if err != nil {
		return err
	}
	_, err = chrome(ctx, o, profile, fmt.Sprintf("--window-size=%d,%d", width, height),
		fmt.Sprintf("--force-device-scale-factor=%g", o.scale), "--screenshot="+target, url)
	return err
}
