package features

// Write is one settings row to store; an empty value deletes it.
type Write struct{ Key, Value string }

// Backing is where one feature's state is kept.
type Backing interface {
	// State reads it; chosen is false when nobody has set it, and the
	// feature's default applies.
	State(rows map[string]string) (on, chosen bool)
	// Writes are the rows to store, in order, for value "0", "1" or "".
	Writes(rows map[string]string, value string) []Write
}

// Toggle keeps a feature in a row that already holds "0" or "1".
func Toggle(settingKey string) Backing { return toggle{settingKey} }

type toggle struct{ key string }

func (t toggle) State(rows map[string]string) (bool, bool) {
	v := rows[t.key]
	return v == ValueOn, v == ValueOn || v == ValueOff
}

func (t toggle) Writes(_ map[string]string, value string) []Write {
	return []Write{{t.key, value}}
}

// Limit keeps a feature in a row holding a number where 0 means off. Switching
// off remembers the number in keepKey, so switching on brings it back. A
// feature backed this way has Default true.
func Limit(settingKey, keepKey string) Backing { return limit{settingKey, keepKey} }

type limit struct{ key, keep string }

func (l limit) State(rows map[string]string) (bool, bool) {
	v := rows[l.key]
	return v != ValueOff, v != ""
}

func (l limit) Writes(rows map[string]string, value string) []Write {
	switch {
	case value == ValueOff && rows[l.key] == ValueOff:
		return nil
	case value == ValueOff:
		return []Write{{l.keep, rows[l.key]}, {l.key, ValueOff}}
	case rows[l.key] != ValueOff && value == ValueOn:
		return nil
	}
	return []Write{{l.key, rows[l.keep]}, {l.keep, ""}}
}
