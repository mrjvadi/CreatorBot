package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/botkit/emoji"
)

// The limits of an animated custom emoji (nilteam-emoji-kit/PROMPT.md step 4,
// https://core.telegram.org/stickers).
const (
	side       = 100
	maxBytes   = 64 * 1000 // a custom emoji; only video stickers may have 256 KB
	maxFPS     = 30
	maxSeconds = 3.0
)

var fileName = regexp.MustCompile(`^\d+_([a-z_]+)\.webm$`)

// findFiles maps each entry's key to its drawn file.
func findFiles(dir string, pack emoji.Pack) (map[string]string, error) {
	list, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, e := range pack.Entries {
		known[e.Key] = true
	}
	files := map[string]string{}
	for _, f := range list {
		m := fileName.FindStringSubmatch(f.Name())
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".webm") {
			continue
		}
		if m == nil || !known[m[1]] || files[m[1]] != "" {
			return nil, fmt.Errorf("%s: not one <number>_<key>.webm per key of the pack", f.Name())
		}
		files[m[1]] = filepath.Join(dir, f.Name())
	}
	return files, nil
}

// video is what ffprobe says about a file.
type video struct {
	Streams []struct {
		Type   string            `json:"codec_type"`
		Codec  string            `json:"codec_name"`
		Width  int               `json:"width"`
		Height int               `json:"height"`
		Rate   string            `json:"r_frame_rate"`
		Tags   map[string]string `json:"tags"`
	} `json:"streams"`
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
}

type prober func(ctx context.Context, path string) (video, error)

func ffprobe(ctx context.Context, path string) (video, error) {
	var v video
	// #nosec G204 -- a fixed program; the path is a file found in --dir
	raw, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_streams", "-show_format", "-of", "json", path).Output()
	if err != nil {
		return v, fmt.Errorf("ffprobe (it must be installed): %w", err)
	}
	return v, json.Unmarshal(raw, &v)
}

func fps(rate string) float64 {
	num, den, _ := strings.Cut(rate, "/")
	n, err := strconv.ParseFloat(num, 64)
	d, derr := strconv.ParseFloat(den, 64)
	if err != nil || derr != nil || d == 0 {
		return 0
	}
	return n / d
}

// problem says what is wrong with a probed file, "" when nothing.
func (v video) problem() string {
	if len(v.Streams) != 1 || v.Streams[0].Type != "video" {
		return "must hold one video stream and no audio"
	}
	s := v.Streams[0]
	alpha := s.Tags["alpha_mode"] + s.Tags["ALPHA_MODE"]
	seconds, err := strconv.ParseFloat(v.Format.Duration, 64)
	switch {
	case s.Codec != "vp9":
		return "codec is " + s.Codec + ", not vp9"
	case s.Width != side || s.Height != side:
		return fmt.Sprintf("size is %dx%d, not %dx%d", s.Width, s.Height, side, side)
	case alpha != "1":
		return "not transparent (alpha_mode=1)"
	case fps(s.Rate) <= 0 || fps(s.Rate) > maxFPS:
		return "frame rate " + s.Rate + " is above 30"
	case err != nil || seconds <= 0 || seconds > maxSeconds:
		return "duration " + v.Format.Duration + " s is above 3"
	}
	return ""
}

// checkFiles refuses the whole run when any file breaks a limit.
func checkFiles(ctx context.Context, probe prober, files map[string]string) error {
	var bad []error
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		path := files[k]
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if info.Size() > maxBytes {
			bad = append(bad, fmt.Errorf("%s: %d bytes, above 64 KB", path, info.Size()))
			continue
		}
		v, err := probe(ctx, path)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if p := v.problem(); p != "" {
			bad = append(bad, fmt.Errorf("%s: %s", path, p))
		}
	}
	return errors.Join(bad...)
}
