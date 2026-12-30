package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// SetUsers records what a bot says its user count is; nil is unknown.
func (s *Store) SetUsers(ctx context.Context, id string, users *int) error {
	return s.exec(ctx, "set users", `update components set users=$2 where id=$1 and users is distinct from $2`, id, users)
}

// Users is a bot's last user count, nil when it is not known.
func (s *Store) Users(ctx context.Context, id string) (*int, error) {
	list, err := query(ctx, s, "users", pgx.RowTo[*int], `select users from components where id=$1`, id)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}
