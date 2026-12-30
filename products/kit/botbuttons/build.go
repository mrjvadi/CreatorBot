package botbuttons

// The short forms a declaration is written with.

// B is a callback button.
func B(key, label, data string) Button { return Button{Key: key, Label: label, Data: data} }

// Link is a link or copy button, known by its label.
func Link(key, label string) Button { return Button{Key: key, Label: label} }

// Rows of data, moved as one block; sample shows in the editor.
func Rows(key, sample string) Button { return Button{Key: key, Label: sample, List: true} }

// Locked keeps the button from being removed.
func (b Button) Locked(l Lock) Button { b.Lock = l; return b }

// Styled is the button's declared colour.
func (b Button) Styled(style string) Button { b.Style = style; return b }

// Closed names the feature switch that hides the button.
func (b Button) Closed(key string) Button { b.Switch = key; return b }

// Row is one row of a declaration.
func Row(b ...Button) []Button { return b }

// S is a screen; target is "" when it cannot be opened from an own button.
func S(id, title, target string, rows ...[]Button) Screen {
	return Screen{ID: id, Title: title, Target: target, Rows: rows}
}

// JoinScreen is the forced-join wall every platform bot shows (botkit/pbot).
func JoinScreen(title, joined, data string) Screen {
	return S("join", title, "", Row(Rows("channel", "…")), Row(B("joined", joined, data).Locked(Join).Styled("primary")))
}
