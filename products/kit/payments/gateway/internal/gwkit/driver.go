package gwkit

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/mrjvadi/products/kit/payments/gateway"
)

// Spec is a driver: its description and how to make its gateway.
type Spec struct {
	I gateway.Info
	// Extra checks a form beyond required and length; nil is nothing more.
	Extra func(c gateway.Config) error
	// Sandbox reports test mode; nil is never.
	Sandbox func(c gateway.Config) bool
	Make    func(c gateway.Config, conn *Conn) gateway.Gateway
}

var _ gateway.Driver = Spec{}

func (s Spec) Info() gateway.Info { return s.I }

// Validate checks required fields and lengths, then Extra.
func (s Spec) Validate(c gateway.Config) error {
	for _, f := range s.I.Fields {
		v := Value(c, f.Name)
		switch {
		case f.Required && v == "":
			return FieldError(f.Name, "required")
		case f.Kind == "text" && f.Max > 0 && utf8.RuneCountInString(v) > f.Max:
			return FieldError(f.Name, "too long")
		}
	}
	if s.Extra != nil {
		return s.Extra(c)
	}
	return nil
}

// FieldError refuses a form.
func FieldError(field, what string) error {
	return &gateway.Refused{Code: "field:" + field, Msg: field + ": " + what, Setup: true}
}

func (s Spec) TestMode(c gateway.Config) bool { return s.Sandbox != nil && s.Sandbox(c) }

// New validates c and makes the gateway, with the secret fields masked.
func (s Spec) New(c gateway.Config, h *http.Client) (gateway.Gateway, error) {
	if err := s.Validate(c); err != nil {
		return nil, err
	}
	trimmed := gateway.Config{}
	var secrets []string
	for _, f := range s.I.Fields {
		trimmed[f.Name] = Value(c, f.Name)
		if f.Secret {
			secrets = append(secrets, trimmed[f.Name])
		}
	}
	return s.Make(trimmed, NewConn(s.I.Kind, h, secrets...)), nil
}

// Value is a field without surrounding space.
func Value(c gateway.Config, name string) string { return strings.TrimSpace(c[name]) }

// On reads a switch.
func On(c gateway.Config, name string) bool {
	switch Value(c, name) {
	case "true", "1", "on":
		return true
	}
	return false
}

// Secret is a required sealed text field.
func Secret(name string) gateway.Field {
	return gateway.Field{Name: name, Secret: true, Required: true, Kind: "text", Max: 512}
}

// Switch is an off-by-default switch.
func Switch(name string) gateway.Field { return gateway.Field{Name: name, Kind: "switch"} }
