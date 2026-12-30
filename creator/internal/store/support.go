package store

import (
	"context"
	"strings"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/instance"
)

// InstanceByUsername is the live instance serving a bot's @username (one bot
// has at most one: migration 0013).
func (s *Store) InstanceByUsername(ctx context.Context, username string) (instance.ID, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
		select id from instances where lower(username) = lower($1) and desired <> 'removed'
		 order by created_at desc limit 1`, username).Scan(&id)
	if err != nil {
		return "", wrap("find bot", err)
	}
	return instance.ID(id), nil
}

// InstanceNames is the @username and owner of each of these instances.
func (s *Store) InstanceNames(ctx context.Context, ids []string) ([]creatorv1.InstanceName, error) {
	rows, err := s.pool.Query(ctx, `
		select i.id, coalesce(i.username, ''), s.user_id
		  from instances i join subscriptions s on s.id = i.subscription_id
		 where i.id = any($1)`, ids)
	if err != nil {
		return nil, wrap("name bots", err)
	}
	defer rows.Close()
	out := []creatorv1.InstanceName{}
	for rows.Next() {
		var n creatorv1.InstanceName
		if err := rows.Scan(&n.Instance, &n.Username, &n.Owner); err != nil {
			return nil, wrap("name bots", err)
		}
		n.Owner = strings.TrimPrefix(n.Owner, "user:")
		out = append(out, n)
	}
	return out, wrap("name bots", rows.Err())
}
