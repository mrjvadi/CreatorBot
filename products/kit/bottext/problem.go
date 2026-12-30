package bottext

// Codes of a Problem. The panel words each one.
const (
	CodeTooBig     = "too_big"
	CodeTooDeep    = "too_deep"
	CodeUnclosed   = "unclosed_tag"
	CodeUnopened   = "unopened_tag"
	CodeBadLink    = "bad_link"
	CodeBadNesting = "bad_nesting"
	CodeUnknownVar = "unknown_value"
	CodeMissingVar = "missing_value"
	CodeEmpty      = "empty"
	CodeTooLong    = "too_long"
	CodeLabel      = "bad_label"
	CodeDuplicate  = "duplicate_label"
	CodeFixed      = "fixed_button"
	CodeUnknownKey = "unknown_key"

	CodeBadLayout     = "bad_layout"
	CodeRowFull       = "row_full"
	CodeTooMany       = "too_many_buttons"
	CodeBadOwn        = "bad_button"
	CodeBadTarget     = "bad_target"
	CodeReplyLink     = "reply_link"
	CodeEmptyKeyboard = "empty_keyboard"
)

// Problem is why a text or label cannot be saved.
type Problem struct {
	Key  string `json:"key,omitempty"`
	Code string `json:"code"`
	// Arg is the tag, value name or length the problem is about.
	Arg string `json:"arg,omitempty"`
	// Hint is the value the owner probably meant.
	Hint string `json:"hint,omitempty"`
}

// Error implements error.
func (p *Problem) Error() string {
	s := "bottext: " + p.Code
	if p.Key != "" {
		s += " in " + p.Key
	}
	if p.Arg != "" {
		s += " (" + p.Arg + ")"
	}
	return s
}

func problem(code, arg string) *Problem { return &Problem{Code: code, Arg: arg} }
