package store

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
)

// Switches returns the switches an operator has turned; the others keep
// their default.
func (s *Store) Switches(ctx context.Context) (map[string]bool, error) {
	type row struct {
		Key string
		On  bool
	}
	rows, err := query(ctx, s, "switches", pgx.RowToStructByPos[row], `select key, enabled from switches`)
	out := map[string]bool{}
	for _, r := range rows {
		out[r.Key] = r.On
	}
	return out, err
}

// SetSwitch turns one switch.
func (s *Store) SetSwitch(ctx context.Context, key string, on bool) error {
	return s.exec(ctx, "set switch", `insert into switches (key,enabled) values ($1,$2) on conflict (key) do update set enabled=$2`, key, on)
}

// People returns who gets alerts and who may use the group bot.
func (s *Store) People(ctx context.Context) (monitorv1.Recipients, error) {
	out := monitorv1.Recipients{Chats: []int64{}, Allowed: []int64{}}
	type row struct {
		ID   int64
		Role string
	}
	rows, err := query(ctx, s, "people", pgx.RowToStructByPos[row], `select telegram_id, role from people order by telegram_id`)
	for _, r := range rows {
		if r.Role == "chat" {
			out.Chats = append(out.Chats, r.ID)
		} else {
			out.Allowed = append(out.Allowed, r.ID)
		}
	}
	return out, err
}

// maxPeople bounds each list of recipients.
const maxPeople = 50

// ErrPeople is a list of recipients that cannot be stored.
var ErrPeople = errors.New("at most 50 non-zero ids per list")

// SetPeople replaces both lists.
func (s *Store) SetPeople(ctx context.Context, p monitorv1.Recipients) error {
	for _, ids := range [][]int64{p.Chats, p.Allowed} {
		if len(ids) > maxPeople || slices.Contains(ids, 0) {
			return ErrPeople
		}
	}
	return s.tx(ctx, "set people", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `delete from people`); err != nil {
			return err
		}
		for role, ids := range map[string][]int64{"chat": p.Chats, "allowed": p.Allowed} {
			for _, id := range ids {
				if _, err := tx.Exec(ctx, `insert into people (telegram_id,role) values ($1,$2) on conflict do nothing`, id, role); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// Note returns a small value the monitor keeps for itself, "" when unset.
func (s *Store) Note(ctx context.Context, key string) (string, error) {
	var v string
	err := s.pool.QueryRow(ctx, `select value from notes where key=$1`, key).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("store: note: %w", err)
	}
	return v, nil
}

// SetNote stores one.
func (s *Store) SetNote(ctx context.Context, key, value string) error {
	return s.exec(ctx, "set note", `insert into notes (key,value) values ($1,$2) on conflict (key) do update set value=$2`, key, value)
}
