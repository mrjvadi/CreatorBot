package tools

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/mrjvadi/nilagent/internal/store"
)

// Links are the person's own public links.
type Links interface {
	List(ctx context.Context, user int64) ([]store.File, error)
	Delete(ctx context.Context, user, id int64) error
}

// Maker draws a picture or speaks a text through a provider.
type Maker interface {
	Image(ctx context.Context, prompt string) ([]byte, error)
	Speech(ctx context.Context, text string) ([]byte, error)
}

// maxJobs bounds the files of one message.
const maxJobs = 5

func mediaTools() []tool { return append(fileTools(), makerTools()...) }

func ownLinks(s *Session) bool {
	return s.who.Private && s.who.Features.FileLink && s.box.Links != nil
}

func fileTools() []tool {
	return []tool{
		{define("fetch_file", "Download a file from a direct address and send it here. Never pirated or login-only material.",
			`{"type":"object","properties":{"url":{"type":"string"},"as":{"type":"string","enum":["auto","video","photo","audio","file"]}},"required":["url"]}`),
			func(s *Session) bool { return s.who.Features.FetchFile && s.box.Fetch && s.who.MayFetch },
			(*Session).fetchFile},
		{define("file_to_link", "Public link (anyone can open it) of the user's file (no url) or of a file at an address.",
			`{"type":"object","properties":{"url":{"type":"string"}}}`),
			func(s *Session) bool {
				return s.who.Private && s.who.Features.FileLink && s.box.Links != nil && s.who.MayLink
			},
			(*Session).fileToLink},
		{define("my_files", "List the user's own public links with size, date and number.", noParams),
			ownLinks, (*Session).myFiles},
		{define("delete_file", "Delete one of the user's own links, by its number from my_files.",
			`{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"]}`),
			ownLinks, (*Session).deleteFile},
	}
}

func makerTools() []tool {
	return []tool{
		{define("create_image", "Draw a new picture from a description; it is sent with your answer.",
			`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`),
			func(s *Session) bool { return s.who.Features.Image && s.box.Maker != nil && s.who.CanDraw },
			(*Session).createImage},
		{define("speak", "Say a text aloud; the audio is sent with your answer.",
			`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`),
			func(s *Session) bool { return s.who.Features.Speech && s.box.Maker != nil && s.who.CanSpeak },
			(*Session).speak},
	}
}

// job takes an address to download. One the person wrote now runs after the
// answer; any other the person has seen waits for their button; none that was
// made up is taken.
func (s *Session) job(kind, raw, as string) (string, error) {
	address, err := s.address(raw)
	if err != nil {
		return "", err
	}
	k, _ := key(address)
	s.mu.Lock()
	defer s.mu.Unlock()
	own := false
	for _, m := range addressRE.FindAllString(s.who.Own, maxJobs*4) {
		if o, ok := key(m); ok && o == k {
			own = true
		}
	}
	switch {
	case !s.seen[k]:
		return "", errText("only an address from the conversation can be downloaded")
	case own && len(s.jobs) < maxJobs:
		s.jobs = append(s.jobs, Job{Kind: kind, URL: address, As: as})
		return "queued: the bot downloads it after your answer and reports the result itself; say so in a few words", nil
	case !own && len(s.pending) < maxPending:
		s.pending = append(s.pending, Action{Kind: kind, Text: address, As: as})
		return "", needsButton
	}
	return "", errText("that is enough files for one message")
}

func (s *Session) fetchFile(_ context.Context, a args) (string, error) {
	return s.job("fetch", a.URL, a.As)
}

func (s *Session) fileToLink(_ context.Context, a args) (string, error) {
	if strings.TrimSpace(a.URL) != "" {
		return s.job("link", a.URL, "")
	}
	if s.who.Media == nil {
		return "", errText("there is no file; ask the user to send it or reply to it")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pending) < maxPending {
		s.pending = append(s.pending, Action{Kind: "upload", Text: s.who.Media.Name})
	}
	return "a button is shown under your answer; the link is made when the user presses it, and anyone with the link can open it. Say so briefly", nil
}

func (s *Session) myFiles(ctx context.Context, _ args) (string, error) {
	files, err := s.box.Links.List(ctx, s.who.User)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "the user has no links", nil
	}
	var b strings.Builder
	for _, f := range files {
		s.see(f.URL)
		until := "does not expire"
		if !f.Expires.IsZero() {
			until = "expires " + f.Expires.In(s.box.Zone).Format("2006-01-02")
		}
		fmt.Fprintf(&b, "[%d] %s, %d KB, %s, %s, %s\n", f.ID, clip(f.Name, 80), f.Size/1024, f.Created.In(s.box.Zone).Format("2006-01-02"), until, f.URL)
	}
	return s.untrusted("the user's file names", b.String()), nil
}

func (s *Session) deleteFile(ctx context.Context, a args) (string, error) {
	if a.ID <= 0 {
		return "", errText("id must be a number from my_files")
	}
	if s.held(Action{Kind: "unlink", ID: a.ID}) {
		return "", needsButton
	}
	if err := s.box.Links.Delete(ctx, s.who.User, a.ID); err != nil {
		return "", errText("there is no such link of yours")
	}
	return "deleted", nil
}

func (s *Session) createImage(ctx context.Context, a args) (string, error) {
	prompt := strings.TrimSpace(a.Text)
	if prompt == "" || utf8.RuneCountInString(prompt) > 1000 {
		return "", errText("describe the picture in at most 1000 characters")
	}
	picture, err := s.box.Maker.Image(ctx, prompt)
	if err != nil {
		return "", errText("the picture service did not answer")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.photos = append(s.photos, picture)
	return "the picture will be sent with your answer", nil
}

func (s *Session) speak(ctx context.Context, a args) (string, error) {
	text := strings.TrimSpace(a.Text)
	if text == "" || utf8.RuneCountInString(text) > 1500 {
		return "", errText("give a text of at most 1500 characters")
	}
	audio, err := s.box.Maker.Speech(ctx, text)
	if err != nil {
		return "", errText("the voice service did not answer")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.audio = append(s.audio, audio)
	return "the audio will be sent with your answer", nil
}
