package pgstore

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestDriverErrorsMapToTheStoreErrors(t *testing.T) {
	cases := []struct {
		name string
		in   error
		want error
	}{
		{"no rows", pgx.ErrNoRows, ErrNotFound},
		{"unique violation", &pgconn.PgError{Code: "23505", ConstraintName: "u"}, ErrConflict},
		{"check violation", &pgconn.PgError{Code: "23514"}, ErrInvalid},
		{"value too long", &pgconn.PgError{Code: "22001"}, ErrInvalid},
		{"wrapped no rows", fmt.Errorf("x: %w", pgx.ErrNoRows), ErrNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := Wrap("op", c.in); !errors.Is(err, c.want) {
				t.Fatalf("%v is not %v", err, c.want)
			}
		})
	}
}

func TestAnUnknownErrorKeepsItsCauseAndNilStaysNil(t *testing.T) {
	cause := errors.New("disk")
	err := Wrap("save", cause)
	if !errors.Is(err, cause) || errors.Is(err, ErrNotFound) || err.Error() != "store: save: disk" {
		t.Fatalf("%v", err)
	}
	if Wrap("save", nil) != nil {
		t.Fatal("nil became an error")
	}
}

func TestOpenWithoutAnInstanceIsRefusedBeforeConnecting(t *testing.T) {
	if _, err := Open(t.Context(), "postgres://127.0.0.1:1/x", Tenant{Setting: "a.b", IdentityFunc: "f()"}); err == nil {
		t.Fatal("a pool with no tenant would see no rows")
	}
}
