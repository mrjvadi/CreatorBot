package payments

import (
	"context"
	"time"
)

// The two lists of a method. With anybody on the allow list, only they are
// offered it; a blocked payer never is.
const (
	Allow = "allow"
	Block = "block"
)

// Access is one payer on a method's list.
type Access struct {
	User int64     `json:"user_id"`
	Mode string    `json:"mode"`
	Note string    `json:"note"`
	By   int64     `json:"by"`
	At   time.Time `json:"at"`
}

// SetAccess puts a payer on a list, or takes them off with mode "".
func (e *Engine) SetAccess(ctx context.Context, kind string, user int64, mode, note string, by int64) error {
	m, err := e.Method(ctx, kind)
	if err != nil {
		return err
	}
	if user <= 0 || len([]rune(note)) > 300 {
		return invalid("user or note")
	}
	switch mode {
	case "":
		_, err = e.c.DB.Exec(ctx, `delete from pay_access where method_id = $1 and user_id = $2`, m.ID, user)
	case Allow, Block:
		_, err = e.c.DB.Exec(ctx, `insert into pay_access (method_id, user_id, mode, note, by_id, at) values ($1,$2,$3,$4,$5,$6)
			on conflict (instance_id, method_id, user_id) do update set mode=$3, note=$4, by_id=$5, at=$6`,
			m.ID, user, mode, note, by, e.now())
	default:
		return invalid("mode is allow or block")
	}
	return err
}

// AccessList lists a method's lists; never nil.
func (e *Engine) AccessList(ctx context.Context, kind string) ([]Access, error) {
	m, err := e.Method(ctx, kind)
	if err != nil {
		return nil, err
	}
	rows, err := e.c.DB.Query(ctx, `select user_id, mode, note, by_id, at from pay_access where method_id = $1 order by at desc limit 500`, m.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Access{}
	for rows.Next() {
		var a Access
		if err := rows.Scan(&a.User, &a.Mode, &a.Note, &a.By, &a.At); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// allowed reports whether the lists of a method let user pay by it.
func allowed(ctx context.Context, q rowQuerier, method, user int64) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `select
		not exists (select 1 from pay_access where method_id = $1 and user_id = $2 and mode = 'block')
		and (not exists (select 1 from pay_access where method_id = $1 and mode = 'allow')
		     or exists (select 1 from pay_access where method_id = $1 and user_id = $2 and mode = 'allow'))`,
		method, user).Scan(&ok)
	return ok, err
}
