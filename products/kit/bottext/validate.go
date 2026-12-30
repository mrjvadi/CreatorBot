package bottext

import (
	"slices"
	"strconv"
	"strings"
)

// keyUnits is what a {{service.key}} counts for when a text is saved. A longer
// value at send time falls back to the default text.
const keyUnits = 128

// checkText parses an owner's source for one text and returns its tree.
func checkText(t Text, vars []Var, src string) ([]Node, error) {
	nodes, err := Parse(strings.TrimSpace(src))
	if err == nil {
		err = checkTree(t, byName(vars), nodes)
	}
	if err == nil && len(Source(nodes)) > MaxSource {
		err = problem(CodeTooBig, "")
	}
	if p, ok := asProblem(err); ok {
		p.Key = t.Key
	}
	return nodes, err
}

// checkTree is what saving demands: names, something to show, and room for the
// longest values.
func checkTree(t Text, vars map[string]Var, nodes []Node) error {
	if err := checkNames(t, vars, nodes); err != nil {
		return err
	}
	worst, visible := 0, false
	walk(nodes, func(n *Node) {
		switch n.Type {
		case NodeVar:
			visible = true
			worst += vars[n.Name].limit()
		case NodeKey:
			visible = true
			worst += keyUnits
		case NodeText:
			visible = visible || strings.TrimSpace(n.Text) != ""
			worst += units(n.Text)
		}
	})
	if !visible {
		return problem(CodeEmpty, "")
	}
	if worst > t.max() {
		return problem(CodeTooLong, strconv.Itoa(worst)+"/"+strconv.Itoa(t.max()))
	}
	return nil
}

// checkNames refuses a value the text does not have and the loss of one it
// must keep.
func checkNames(t Text, vars map[string]Var, nodes []Node) error {
	used, unknown := map[string]bool{}, ""
	walk(nodes, func(n *Node) {
		if n.Type != NodeVar {
			return
		}
		if _, ok := vars[n.Name]; !ok && unknown == "" {
			unknown = n.Name
		}
		used[n.Name] = true
	})
	if unknown != "" {
		return &Problem{Code: CodeUnknownVar, Arg: unknown, Hint: closest(unknown, vars)}
	}
	if i := slices.IndexFunc(t.Required, func(name string) bool { return !used[name] }); i >= 0 {
		return problem(CodeMissingVar, t.Required[i])
	}
	return nil
}

// closest is the known name at most two edits from word, or "".
func closest(word string, vars map[string]Var) string {
	best, dist := "", 3
	word = strings.ToLower(word)
	for name := range vars {
		if d := distance(word, name); d < dist || d == dist && name < best {
			best, dist = name, d
		}
	}
	return best
}

// distance is the Levenshtein distance of two ASCII words.
func distance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(a); i++ {
		diag := row[0]
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			diag, row[j] = row[j], min(row[j]+1, row[j-1]+1, diag+cost)
		}
	}
	return row[len(b)]
}

// checkLabel normalises a button label: one line of 1 to 32 characters that
// cannot be taken for a command.
func checkLabel(s string) (string, error) {
	s = strings.TrimSpace(cleanOwner(s))
	if s == "" || units(s) > MaxLabel || strings.ContainsAny(s, "\n\t") || strings.HasPrefix(s, "/") {
		return "", problem(CodeLabel, "")
	}
	return s, nil
}
