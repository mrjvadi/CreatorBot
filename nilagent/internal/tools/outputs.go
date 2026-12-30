package tools

import (
	"slices"

	"github.com/mrjvadi/nilagent/internal/requests"
)

// Job is a file to move after the answer: "fetch" brings a link into the chat,
// "link" puts a link's file on the CDN, "upload" the file that was sent.
type Job struct {
	Kind, URL, As string
}

// Poll is a poll to open in the group.
type Poll struct {
	Question string
	Options  []string
}

// Outputs is what a run made besides its words.
type Outputs struct {
	Jobs   []Job
	Charts []string // addresses of chart pictures
	Audio  [][]byte
	Poll   *Poll
	// Kept are the standing requests stored by this run.
	Kept []requests.Request
	// Wishes are the reminders whose place the bot asks with buttons.
	Wishes []int64
}

// Outputs are what is to be sent after the answer.
func (s *Session) Outputs() Outputs {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Outputs{Jobs: slices.Clone(s.jobs), Charts: slices.Clone(s.charts), Audio: slices.Clone(s.audio), Poll: s.poll, Kept: slices.Clone(s.kept), Wishes: slices.Clone(s.wishes)}
}
