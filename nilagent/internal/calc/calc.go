// Package calc evaluates an arithmetic expression with its own parser: numbers,
// + - * / % ^, parentheses, a few functions and the constants pi and e.
// Nothing is executed.
package calc

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Limits of one expression.
const (
	maxLength = 500
	maxDepth  = 50
)

var (
	// ErrSyntax is text that is not an expression.
	ErrSyntax = errors.New("calc: that is not an expression I can read")
	// ErrResult is a result that is not a finite number.
	ErrResult = errors.New("calc: the result is not a finite number")
)

type parser struct {
	s     string
	i     int
	depth int
}

// Eval computes expr.
func Eval(expr string) (float64, error) {
	if len(expr) > maxLength {
		return 0, ErrSyntax
	}
	p := &parser{s: strings.NewReplacer("×", "*", "÷", "/", "−", "-", " ", "", "\n", "", "\t", "", ",", "").Replace(expr)}
	v, err := p.sum()
	if err != nil {
		return 0, err
	}
	if p.i != len(p.s) || p.s == "" {
		return 0, ErrSyntax
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, ErrResult
	}
	return v, nil
}

// Format writes a result without needless digits.
func Format(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return strconv.FormatFloat(v, 'g', 12, 64)
}

func (p *parser) peek() byte {
	if p.i >= len(p.s) {
		return 0
	}
	return p.s[p.i]
}

func (p *parser) take(c byte) bool {
	if p.peek() != c {
		return false
	}
	p.i++
	return true
}

func (p *parser) sum() (float64, error) {
	v, err := p.product()
	for err == nil {
		var r float64
		switch {
		case p.take('+'):
			r, err = p.product()
			v += r
		case p.take('-'):
			r, err = p.product()
			v -= r
		default:
			return v, nil
		}
	}
	return 0, err
}

func (p *parser) product() (float64, error) {
	v, err := p.unary()
	for err == nil {
		op := p.peek()
		if op != '*' && op != '/' && op != '%' {
			return v, nil
		}
		p.i++
		var r float64
		if r, err = p.unary(); err == nil {
			v = apply(op, v, r)
		}
	}
	return 0, err
}

func apply(op byte, a, b float64) float64 {
	switch op {
	case '*':
		return a * b
	case '/':
		return a / b
	}
	return math.Mod(a, b)
}

// unary binds looser than ^, so -2^2 is -4.
func (p *parser) unary() (float64, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxDepth {
		return 0, ErrSyntax
	}
	if p.take('-') {
		v, err := p.unary()
		return -v, err
	}
	if p.take('+') {
		return p.unary()
	}
	v, err := p.atom()
	if err != nil || !p.take('^') {
		return v, err
	}
	e, err := p.unary()
	return math.Pow(v, e), err
}

func (p *parser) atom() (float64, error) {
	if p.take('(') {
		v, err := p.sum()
		if err == nil && !p.take(')') {
			err = ErrSyntax
		}
		return v, err
	}
	if c := p.peek(); c >= '0' && c <= '9' || c == '.' {
		return p.number()
	}
	return p.named()
}

func (p *parser) number() (float64, error) {
	start := p.i
	for c := p.peek(); c >= '0' && c <= '9' || c == '.'; c = p.peek() {
		p.i++
	}
	v, err := strconv.ParseFloat(p.s[start:p.i], 64)
	if err != nil {
		return 0, ErrSyntax
	}
	return v, nil
}

func (p *parser) named() (float64, error) {
	start := p.i
	for c := p.peek(); c >= 'a' && c <= 'z' || p.i > start && c >= '0' && c <= '9'; c = p.peek() {
		p.i++
	}
	name := p.s[start:p.i]
	switch name {
	case "pi":
		return math.Pi, nil
	case "e":
		return math.E, nil
	}
	f, ok := function(name)
	if !ok || p.peek() != '(' {
		return 0, fmt.Errorf("%w: %q", ErrSyntax, name)
	}
	v, err := p.atom()
	return f(v), err
}

func function(name string) (func(float64) float64, bool) {
	switch name {
	case "sqrt":
		return math.Sqrt, true
	case "abs":
		return math.Abs, true
	case "round":
		return math.Round, true
	case "floor":
		return math.Floor, true
	case "ceil":
		return math.Ceil, true
	case "ln":
		return math.Log, true
	case "log", "log10":
		return math.Log10, true
	case "exp":
		return math.Exp, true
	case "sin":
		return math.Sin, true
	case "cos":
		return math.Cos, true
	case "tan":
		return math.Tan, true
	}
	return nil, false
}
