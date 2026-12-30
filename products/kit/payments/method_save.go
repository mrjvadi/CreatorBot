package payments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/payments/gateway"
)

// MethodInput is what the owner saves. Values holds fields by name; a secret
// left out or empty keeps what is stored, and Clear removes secrets.
type MethodInput struct {
	Kind               string
	Label              string
	Enabled            bool
	Min, Max           int64
	Note               string
	MinAccountDays     int
	AutoApproveMinutes int
	Values             map[string]string
	Clear              []string
	Version            int64 // of the method that was read; 0 creates it
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// checkValues refuses a field the kind does not have or a value too long.
func checkValues(info KindInfo, values map[string]string) error {
	for name, v := range values {
		i := slices.IndexFunc(info.Fields, func(f gateway.Field) bool { return f.Name == name })
		if i < 0 {
			return invalid("unknown field %s", name)
		}
		if err := checkValue(info.Fields[i], v); err != nil {
			return err
		}
	}
	return nil
}

func checkValue(f gateway.Field, v string) error {
	switch f.Kind {
	case "number":
		n, err := strconv.ParseInt(v, 10, 64)
		if v != "" && (err != nil || n < 0 || (f.Max > 0 && n > int64(f.Max))) {
			return invalid("field %s must be a number", f.Name)
		}
	case "switch":
		if !slices.Contains([]string{"", "0", "1", "true", "false"}, v) {
			return invalid("field %s is a switch", f.Name)
		}
	default:
		limit := f.Max
		if limit <= 0 {
			limit = 500
		}
		if len([]rune(v)) > limit || strings.ContainsAny(v, "\n\r") {
			return invalid("field %s is too long", f.Name)
		}
	}
	return nil
}

func (in MethodInput) check() error {
	switch {
	case in.Min < 0 || in.Max < 0 || (in.Max > 0 && in.Min > in.Max):
		return invalid("minimum and maximum amount")
	case in.MinAccountDays < 0 || in.MinAccountDays > 3650:
		return invalid("minimum account age")
	case in.AutoApproveMinutes < 0 || in.AutoApproveMinutes > 7*24*60:
		return invalid("auto approve is at most 7 days")
	case len([]rune(in.Label)) > 64 || len([]rune(in.Note)) > 500:
		return invalid("label or note is too long")
	}
	return nil
}

// SaveMethod creates (Version 0) or changes the method of a kind. A stale
// Version is ErrState.
func (e *Engine) SaveMethod(ctx context.Context, in MethodInput) (Method, error) {
	info, ok := e.kind(in.Kind)
	if !ok {
		return Method{}, invalid("unknown kind")
	}
	if err := in.check(); err != nil {
		return Method{}, err
	}
	if err := checkValues(info, in.Values); err != nil {
		return Method{}, err
	}
	var out Method
	err := e.inTx(ctx, func(tx pgx.Tx) error {
		old, err := e.methodBy(ctx, tx, `kind = $1 for update`, in.Kind)
		missing := errors.Is(err, ErrNotFound)
		if err != nil && !missing {
			return err
		}
		if in.Version != old.Version {
			return ErrState
		}
		values, sealed, err := e.merge(info, old, in)
		if err != nil {
			return err
		}
		cfg, _ := json.Marshal(values)
		public := old.PublicID
		if missing {
			public = token()
		}
		q := `update pay_methods set label=$2, enabled=$3, min_minor=$4, max_minor=$5, note=$6, config=$7, secret=$8,
			min_account_days=$9, auto_approve_minutes=$10, version=version+1, problem='' where kind=$1 and public_id=$11`
		if missing {
			q = `insert into pay_methods (kind, label, enabled, min_minor, max_minor, note, config, secret,
				min_account_days, auto_approve_minutes, public_id, position)
				values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11, (select coalesce(max(position),0)+1 from pay_methods))`
		}
		if _, err := tx.Exec(ctx, q, in.Kind, in.Label, in.Enabled, in.Min, in.Max, in.Note, cfg, sealed,
			in.MinAccountDays, in.AutoApproveMinutes, public); err != nil {
			if unique(err) {
				return ErrState
			}
			return err
		}
		out, err = e.methodBy(ctx, tx, `kind = $1`, in.Kind)
		return err
	})
	return out, err
}

// merge lays a form over the stored values and seals the secrets.
func (e *Engine) merge(info KindInfo, old Method, in MethodInput) (map[string]string, []byte, error) {
	secrets, err := e.open(old)
	if err != nil {
		return nil, nil, err
	}
	values := map[string]string{}
	for k, v := range old.Values {
		values[k] = v
	}
	for _, f := range info.Fields {
		v, given := in.Values[f.Name]
		switch {
		case f.Secret && slices.Contains(in.Clear, f.Name):
			delete(secrets, f.Name)
		case f.Secret && v != "":
			secrets[f.Name] = strings.TrimSpace(v)
		case !f.Secret && given:
			values[f.Name] = strings.TrimSpace(v)
		}
	}
	if in.Enabled {
		if err := e.validate(in.Kind, values, secrets); err != nil {
			return nil, nil, err
		}
	}
	if len(secrets) == 0 {
		return values, nil, nil
	}
	raw, _ := json.Marshal(secrets)
	sealed, err := e.c.Box.Seal(string(raw), e.aad(in.Kind))
	return values, sealed, err
}

// validate asks the driver about a method that is being switched on.
func (e *Engine) validate(kind string, values, secrets map[string]string) error {
	d, ok := e.drivers[kind]
	if !ok {
		return nil
	}
	c := gateway.Config{}
	for k, v := range values {
		c[k] = v
	}
	for k, v := range secrets {
		c[k] = v
	}
	if err := d.Validate(c); err != nil {
		var r *gateway.Refused
		if errors.As(err, &r) {
			return invalid("%s", r.Msg)
		}
		return invalid("the gateway settings are not accepted")
	}
	return nil
}
