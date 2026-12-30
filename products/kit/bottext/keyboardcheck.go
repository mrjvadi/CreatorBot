package bottext

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

// draft is the keyboards as they would be after a save.
type draft struct {
	page *page
	// all are every stored override, current those of this language and
	// changes the ones being saved.
	all, merged, changes map[string]Override
}

// checkKeyboards refuses a save that would leave a keyboard Telegram or the
// flow cannot use.
func (p *page) checkKeyboards(all, current, changes map[string]Override) []*Problem {
	merged := maps.Clone(current)
	if merged == nil {
		merged = map[string]Override{}
	}
	maps.Copy(merged, changes)
	d := draft{page: p, all: all, merged: merged, changes: changes}
	if pr := d.checkOwnCount(); pr != nil {
		return []*Problem{pr}
	}
	for _, s := range p.reg.Screens {
		if pr := d.checkScreen(s); pr != nil {
			return []*Problem{pr}
		}
	}
	return nil
}

func (d draft) checkOwnCount() *Problem {
	live, kept, adding := 0, 0, ""
	for key, o := range d.merged {
		if !strings.HasPrefix(key, ownPrefix) {
			continue
		}
		kept++
		if own, ok := decode[OwnButton](o); ok && !own.Removed {
			live++
		}
		if _, mine := d.changes[key]; mine {
			adding = key
		}
	}
	if adding != "" && (live > MaxOwn || kept > maxOwnKept) {
		return &Problem{Key: adding, Code: CodeTooMany, Arg: strconv.Itoa(MaxOwn)}
	}
	return nil
}

// items are the buttons of a screen in the arrangement in force, the new ones
// of the declaration included.
func (d draft) items(s Screen) []string {
	declared := declaredLayout(s)
	lay, ok := decode[Layout](d.merged[layoutPrefix+s.ID])
	if !ok {
		lay = declared
	}
	out := slices.Concat(lay.Rows...)
	for _, key := range slices.Concat(declared.Rows...) {
		if !slices.Contains(out, key) && !slices.Contains(lay.Off, key) {
			out = append(out, key)
		}
	}
	return out
}

// shown is the label of an item and whether it is on the keyboard.
func (d draft) shown(s Screen, id string) (label string, on bool) {
	if own, isOwn := strings.CutPrefix(id, ownMark); isOwn {
		return d.ownLabel(own)
	}
	keys, _ := screenKeys(s)
	btn, ok := keys[id]
	if !ok {
		return "", false
	}
	o := d.merged[id]
	if o.Value != nil {
		return *o.Value, btn.Fixed || !o.Hidden
	}
	return btn.Default, btn.Fixed || !o.Hidden
}

func (d draft) ownLabel(id string) (string, bool) {
	own, ok := decode[OwnButton](d.merged[ownPrefix+id])
	if !ok || own.Removed {
		return "", false
	}
	if o := d.merged[labelPrefix+id]; o.Value != nil {
		return *o.Value, true
	}
	// Another language's words stand in, as when the bot sends it.
	for _, l := range d.page.book.cat.Languages() {
		if o := d.all[storeKey(l.Code, labelPrefix+id)]; o.Value != nil && l.Code != d.page.code {
			return *o.Value, true
		}
	}
	return "", true
}

// checkItem checks that an own button placed on a screen exists and can be
// there.
func (d draft) checkItem(s Screen, id string) *Problem {
	name, isOwn := strings.CutPrefix(id, ownMark)
	if !isOwn {
		return nil
	}
	own, ok := decode[OwnButton](d.merged[ownPrefix+name])
	key := ownPrefix + name
	if !ok {
		return &Problem{Key: key, Code: CodeBadOwn}
	}
	if own.Removed {
		return nil
	}
	if label, _ := d.ownLabel(name); label == "" {
		return &Problem{Key: labelPrefix + name, Code: CodeLabel}
	}
	if s.Reply && own.Kind == OwnLink {
		return &Problem{Key: key, Code: CodeReplyLink}
	}
	if own.Kind == OwnText && !d.hasText(name) {
		return &Problem{Key: textPrefix + name, Code: CodeEmpty}
	}
	return nil
}

func (d draft) hasText(id string) bool {
	if d.merged[textPrefix+id].Value != nil {
		return true
	}
	for _, l := range d.page.book.cat.Languages() {
		if l.Code != d.page.code && d.all[storeKey(l.Code, textPrefix+id)].Value != nil {
			return true
		}
	}
	return false
}

// touches reports whether the save changes an item of a screen.
func (d draft) touches(s Screen, id string) bool {
	if _, ok := d.changes[layoutPrefix+s.ID]; ok {
		return true
	}
	if name, isOwn := strings.CutPrefix(id, ownMark); isOwn {
		for _, prefix := range []string{ownPrefix, labelPrefix, textPrefix} {
			if _, ok := d.changes[prefix+name]; ok {
				return true
			}
		}
		return false
	}
	_, ok := d.changes[id]
	return ok
}

func (d draft) checkScreen(s Screen) *Problem {
	items := d.items(s)
	anyMine := false
	for _, id := range items {
		if !d.touches(s, id) {
			continue
		}
		anyMine = true
		if pr := d.checkItem(s, id); pr != nil {
			return pr
		}
	}
	keys, pr := d.checkLabels(s, items)
	if pr != nil {
		return pr
	}
	_, arranged := d.changes[layoutPrefix+s.ID]
	if s.Reply && keys == 0 && (arranged || anyMine) {
		return &Problem{Key: layoutPrefix + s.ID, Code: CodeEmptyKeyboard}
	}
	return nil
}

// checkLabels counts the buttons shown and refuses a label the save would put
// on two of them.
func (d draft) checkLabels(s Screen, items []string) (int, *Problem) {
	seen := map[string]string{}
	count := 0
	for _, id := range items {
		if id == dataItem {
			count++
			continue
		}
		label, on := d.shown(s, id)
		if !on {
			continue
		}
		count++
		other, dup := seen[label]
		mine := d.touches(s, id)
		if dup && label != "" && (mine || d.touches(s, other)) {
			key := id
			if !mine {
				key = other
			}
			return count, &Problem{Key: d.problemKey(s, key), Code: CodeDuplicate, Arg: label}
		}
		seen[label] = id
	}
	return count, nil
}

// problemKey is the change a refusal of an item points at.
func (d draft) problemKey(s Screen, id string) string {
	if name, isOwn := strings.CutPrefix(id, ownMark); isOwn {
		return labelPrefix + name
	}
	if _, ok := d.changes[id]; ok {
		return id
	}
	return layoutPrefix + s.ID
}
