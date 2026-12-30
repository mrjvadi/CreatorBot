package tools

import (
	"context"
	"fmt"

	"github.com/mrjvadi/nilagent/internal/calc"
)

func otherTools() []tool {
	return []tool{
		{define("calculate", "Compute an arithmetic expression exactly: + - * / % ^, parentheses, sqrt, abs, round, floor, ceil, ln, log, exp, sin, cos, tan, pi, e.",
			`{"type":"object","properties":{"expression":{"type":"string"}},"required":["expression"]}`),
			func(s *Session) bool { return s.who.Features.Calculator },
			func(_ *Session, _ context.Context, a args) (string, error) {
				v, err := calc.Eval(a.Expression)
				if err != nil {
					return "", errText(err.Error())
				}
				return calc.Format(v), nil
			}},
		{define("read_file", "Read the file the user sent. A long file is read in parts: pass the offset given at the end of a part.",
			`{"type":"object","properties":{"offset":{"type":"integer"}}}`),
			func(s *Session) bool { return s.who.Features.Files && s.who.File != nil },
			(*Session).readFile},
	}
}

func (s *Session) readFile(_ context.Context, a args) (string, error) {
	text := []rune(s.who.File.Text)
	if a.Offset < 0 || a.Offset > len(text) {
		return "", errText("offset is outside the file")
	}
	end := min(a.Offset+maxPageRunes, len(text))
	out := s.untrusted("the file "+clip(s.who.File.Name, 100), string(text[a.Offset:end]))
	if end < len(text) {
		out += fmt.Sprintf("\nmore follows: offset %d of %d", end, len(text))
	}
	return out, nil
}
