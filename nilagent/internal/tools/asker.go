package tools

import (
	"context"

	"github.com/mrjvadi/nilagent/internal/requests"
	"github.com/mrjvadi/nilagent/internal/settings"
)

// File is a text file the person sent.
type File struct {
	Name string
	Text string
}

// Asker is the run the tools work for.
type Asker struct {
	User, Chat int64
	Private    bool
	Features   settings.Features
	// Said is what the person wrote and the links of earlier answers: the
	// addresses that may always be opened.
	Said []string
	File *File
	// Question is what the person asked, in their own words.
	Question string
	// Lang is "fa", "en" or "" for the question's language.
	Lang string
	// Outside is true when the prompt already holds text of others: a forwarded
	// message, a quoted one, or what was said in a group.
	Outside bool
	// Own is what the person themself wrote now: its links may be downloaded
	// without a button. Before is what they wrote the time before.
	Own, Before string
	// Media is the file sent with, or replied to by, this message.
	Media *Media
	// MayFetch and MayLink are what this person may do with files, and MaxMB
	// the largest of them.
	MayFetch, MayLink bool
	MaxMB             int
	// CanDraw and CanSpeak are true when a provider is set up for it.
	CanDraw, CanSpeak bool
	// Group is the chat of a group, 0 in private; MayGroup asks Telegram
	// whether the asker administers it now.
	Group    int64
	MayGroup func(context.Context) bool
	// Requests are the standing requests in force here.
	Requests requests.Set
}

// Media is a file the person wants a link of.
type Media struct {
	Name string
	Size int64
}

// Source is a page an answer used.
type Source struct{ Title, URL string }
