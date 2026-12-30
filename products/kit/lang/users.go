package lang

import (
	"context"
	_ "embed" // users.sql is the one copy of the DDL
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/pgstore"
)

//go:embed users.sql
var usersSQL string

// UsersSQL is the DDL of bot_user_lang with the product's own names.
func UsersSQL(currentInstanceFn, appRole string) string {
	return strings.NewReplacer("CURRENT_INSTANCE", currentInstanceFn, "APP_ROLE", appRole).Replace(usersSQL)
}

// PGUsers is Users on that table. The pool must be opened as the instance
// (pgstore.Open): Row-Level Security does the isolation.
type PGUsers struct{ Pool *pgxpool.Pool }

// UserLang implements Users.
func (p PGUsers) UserLang(ctx context.Context, user int64) (string, error) {
	var code string
	err := p.Pool.QueryRow(ctx, `select lang from bot_user_lang where user_id = $1`, user).Scan(&code)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return code, pgstore.Wrap("user language", err)
}

// SetUserLang implements Users.
func (p PGUsers) SetUserLang(ctx context.Context, user int64, code string) error {
	var err error
	if code == "" {
		_, err = p.Pool.Exec(ctx, `delete from bot_user_lang where user_id = $1`, user)
	} else {
		_, err = p.Pool.Exec(ctx, `insert into bot_user_lang (user_id, lang) values ($1, $2)
			on conflict (instance_id, user_id) do update set lang = excluded.lang`, user, code)
	}
	return pgstore.Wrap("save user language", err)
}
