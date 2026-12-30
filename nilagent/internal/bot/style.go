package bot

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/mrjvadi/nilagent/internal/requests"
)

// maxNote bounds what a lesson is told of the way answers are wanted.
const maxNote = 600

// styleOf is the way answers are wanted here: a note for the model, and a key
// that changes whenever the persona, the group's rules or a standing request
// does, so that what was learned in one tone is not said in another.
func styleOf(v visit, set requests.Set) (key, note string) {
	effect := set.Effect()
	var parts []string
	add := func(name, value string) {
		if value != "" {
			parts = append(parts, name+": "+value)
		}
	}
	p := v.set.Persona
	add("your name", p.Name)
	add("tone", p.Tone)
	add("character", p.Character)
	if v.group != nil {
		add("the group's rules", v.group.Settings.Rules)
	}
	add("tone asked for", effect.Tone)
	add("length asked for", effect.Length)
	add("emoji asked for", effect.Emoji)
	note = strings.Join(parts, "; ")
	// Separate reusable lessons when the operator changes the policy.
	add("rules", p.Rules)
	add("learning", p.LearningGuide)
	add("review", p.ReviewGuide)
	sum := sha256.Sum256([]byte(strings.Join(parts, "; ")))
	return hex.EncodeToString(sum[:6]), clipRunes(note, maxNote)
}
