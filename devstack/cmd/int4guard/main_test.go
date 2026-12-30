package main

import (
	"go/types"
	"testing"
)

func TestTheFormsThatTurnAParameterInto32Bits(t *testing.T) {
	for sql, want := range map[string]bool{
		`values (nullif($8, 0))`:               true,
		`where ($3 = 0 or id < $3)`:            true,
		`coalesce($2, 0)`:                      true,
		`case when $4 <> 0 then 1 end`:         true,
		`where 0 < $1`:                         true,
		`($7::int = 0)`:                        true,
		`values (nullif($8::bigint, 0))`:       false,
		`where telegram_id = $1 and code = $2`: false,
	} {
		if got := untyped.MatchString(sql); got != want {
			t.Errorf("%q: %v, want %v", sql, got, want)
		}
	}
}

func TestOnly64BitNumbersAreWide(t *testing.T) {
	id := types.NewNamed(types.NewTypeName(0, nil, "ID", nil), types.Typ[types.Int64], nil)
	for _, x := range []types.Type{types.Typ[types.Int64], types.NewPointer(types.Typ[types.Int64]), types.NewSlice(id), id} {
		if !wide(x) {
			t.Errorf("%s is not wide", x)
		}
	}
	for _, x := range []types.Type{types.Typ[types.Int], types.Typ[types.Int32], types.Typ[types.String]} {
		if wide(x) {
			t.Errorf("%s is wide", x)
		}
	}
}
