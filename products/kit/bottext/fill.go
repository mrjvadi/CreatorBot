package bottext

// Values are the strings a product computes for one message, by Var name.
type Values map[string]string

// prepare makes one value safe to place: cleaned, unable to become a link when
// a user chose it, and no longer than the Var allows.
func prepare(v Var, raw string, inCode bool) string {
	s := cleanValue(raw)
	// Telegram finds nothing inside code, and a word joiner would end up in
	// what the user copies.
	if v.Kind == KindText && !v.Clickable && !inCode {
		s = defang(s)
	}
	return cut(s, v.limit())
}

// fill copies the tree and puts a value in every var and key leaf, in one pass:
// what is put in is never looked at again. keys maps a service key to its text.
func fill(nodes []Node, vars map[string]Var, values Values, keys map[string]string, inCode bool) []Node {
	out := make([]Node, len(nodes))
	for i, n := range nodes {
		switch n.Type {
		case NodeVar:
			n.Text = prepare(vars[n.Name], values[n.Name], inCode)
		case NodeKey:
			if s, ok := keys[n.Name]; ok {
				n.Text = s
			} else {
				n.Text = "{{" + n.Name + "}}"
			}
		case NodeEl:
			n.Children = fill(n.Children, vars, values, keys, inCode || n.Tag == TagCode || n.Tag == TagPre)
		}
		out[i] = n
	}
	return out
}

func byName(vars []Var) map[string]Var {
	out := make(map[string]Var, len(vars))
	for _, v := range vars {
		if _, ok := out[v.Name]; !ok {
			out[v.Name] = v
		}
	}
	return out
}
