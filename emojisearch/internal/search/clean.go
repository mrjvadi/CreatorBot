package search

import (
	"regexp"

	emojiv1 "github.com/mrjvadi/platform-contracts/emoji/v1"
)

var (
	setName = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	emojiID = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
)

const maxTitle = 64

// clean keeps only well formed public identifiers: titles are other people's
// text and are cut.
func clean(in emojiv1.SearchReply) emojiv1.SearchReply {
	out := emojiv1.SearchReply{Sets: []emojiv1.Set{}, IDs: []string{}}
	for _, s := range in.Sets {
		if !setName.MatchString(s.Name) || len(out.Sets) == emojiv1.MaxSets {
			continue
		}
		if r := []rune(s.Title); len(r) > maxTitle {
			s.Title = string(r[:maxTitle])
		}
		if !emojiID.MatchString(s.Cover) {
			s.Cover = ""
		}
		s.Count = max(0, min(s.Count, 10000))
		out.Sets = append(out.Sets, s)
	}
	for _, id := range in.IDs {
		if emojiID.MatchString(id) && len(out.IDs) < emojiv1.MaxIDs {
			out.IDs = append(out.IDs, id)
		}
	}
	return out
}
