package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// What the operator may do with a release: which of the three states it is in
// (dev, released, withdrawn), its label, and whether it can be deleted. Every
// command is one transaction that first takes the product row, so it cannot
// interleave with a plan being created on, or a floor being moved under, the
// same product, and first writes its key to version_admin_log, so a repeat
// answers what the first did (and the log is the audit trail).

// stateOf is the one definition of a release's state: released is the flag
// every older query reads, withdrawn is the moment it was taken back.
func stateOf(released bool, withdrawnAt *time.Time) creatorv1.VersionState {
	switch {
	case released:
		return creatorv1.VersionReleased
	case withdrawnAt != nil:
		return creatorv1.VersionWithdrawn
	}
	return creatorv1.VersionDev
}

// versionFacts is a release as a state command reads it, with its product and
// the row locks held.
type versionFacts struct {
	ID, Product, Label string
	Released           bool
	WithdrawnAt        *time.Time
	CreatedAt          time.Time
	IsFloor            bool
}

func (f versionFacts) state() creatorv1.VersionState { return stateOf(f.Released, f.WithdrawnAt) }

// lockVersion reads a release and locks it and its product.
func lockVersion(ctx context.Context, tx pgx.Tx, id string) (versionFacts, error) {
	var f versionFacts
	err := tx.QueryRow(ctx, `
		select v.id, v.product_id, v.version, v.released, v.withdrawn_at, v.created_at,
		       coalesce(p.security_floor_version_id = v.id, false)
		  from product_versions v join products p on p.id = v.product_id
		 where v.id = $1 for update of p, v`, id).
		Scan(&f.ID, &f.Product, &f.Label, &f.Released, &f.WithdrawnAt, &f.CreatedAt, &f.IsFloor)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return f, refuse(codeNotFound, "", "release %q not found", id)
		}
		return f, wrap("lock version", err)
	}
	return f, nil
}

// loggedCommand is what runLogged needs of one operator command.
type loggedCommand struct {
	Key, By, Action, Subject, Detail string
}

// runLogged runs do inside a transaction, after recording the command's key.
// A key seen before answers the stored result and runs nothing.
func (s *Store) runLogged(ctx context.Context, c loggedCommand, do func(pgx.Tx) (creatorv1.VersionChanged, error)) (creatorv1.VersionChanged, error) {
	var out creatorv1.VersionChanged
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			insert into version_admin_log (key, actor, action, subject, detail) values ($1, $2, $3, $4, $5)
			on conflict (key) do nothing`, c.Key, c.By, c.Action, c.Subject, c.Detail)
		if err != nil {
			return wrap("log version command", err)
		}
		if tag.RowsAffected() == 0 {
			var raw string
			if err := tx.QueryRow(ctx, `select outcome from version_admin_log where key = $1`, c.Key).Scan(&raw); err != nil {
				return wrap("read logged command", err)
			}
			return json.Unmarshal([]byte(raw), &out)
		}
		if out, err = do(tx); err != nil {
			return err
		}
		raw, err := json.Marshal(out)
		if err != nil {
			return fmt.Errorf("store: encode version command result: %w", err)
		}
		_, err = tx.Exec(ctx, `update version_admin_log set outcome = $2 where key = $1`, c.Key, string(raw))
		return wrap("record version command result", err)
	})
	return out, err
}

// validTransition lists the moves between states. A withdrawn release goes
// back to dev first: it was broken, so it is looked at before it is shown.
func validTransition(from, to creatorv1.VersionState) bool {
	switch from {
	case creatorv1.VersionDev:
		return to == creatorv1.VersionReleased || to == creatorv1.VersionWithdrawn
	case creatorv1.VersionReleased:
		return to == creatorv1.VersionDev || to == creatorv1.VersionWithdrawn
	case creatorv1.VersionWithdrawn:
		return to == creatorv1.VersionDev
	}
	return false
}

// SetVersionState moves a release between dev, released and withdrawn.
func (s *Store) SetVersionState(ctx context.Context, req creatorv1.SetVersionState, now time.Time) (creatorv1.VersionChanged, error) {
	return s.runLogged(ctx, loggedCommand{Key: req.Key, By: req.By, Action: "state", Subject: req.VersionID,
		Detail: string(req.State) + ": " + strings.TrimSpace(req.Reason)},
		func(tx pgx.Tx) (creatorv1.VersionChanged, error) {
			return applyState(ctx, tx, req.VersionID, req.State, strings.TrimSpace(req.Reason), req.By, now)
		})
}

func applyState(ctx context.Context, tx pgx.Tx, id string, to creatorv1.VersionState, reason, by string, now time.Time) (creatorv1.VersionChanged, error) {
	f, err := lockVersion(ctx, tx, id)
	if err != nil {
		return creatorv1.VersionChanged{}, err
	}
	from := f.state()
	if from == to {
		return creatorv1.VersionChanged{ID: id, State: to}, nil
	}
	if !validTransition(from, to) {
		return creatorv1.VersionChanged{}, refuse(codeFailedPrecondition, creatorv1.ReasonBadTransition,
			"a %s release cannot become %s; a withdrawn release goes back to dev first", from, to)
	}
	switch {
	case to == creatorv1.VersionReleased:
		err = checkReleasable(ctx, tx, f)
	default:
		err = checkHideable(ctx, tx, f)
	}
	if err != nil {
		return creatorv1.VersionChanged{}, err
	}
	if to == creatorv1.VersionWithdrawn && reason == "" {
		return creatorv1.VersionChanged{}, refuse(codeInvalidArgument, creatorv1.ReasonReasonRequired, "a withdrawal needs a reason")
	}
	if err := writeState(ctx, tx, id, to, reason, by, now); err != nil {
		return creatorv1.VersionChanged{}, err
	}
	return creatorv1.VersionChanged{ID: id, State: to}, nil
}

func writeState(ctx context.Context, tx pgx.Tx, id string, to creatorv1.VersionState, reason, by string, now time.Time) error {
	_, err := tx.Exec(ctx, `
		update product_versions
		   set released = ($2::text = 'released'),
		       released_at = case when $2::text = 'released' and not released then $5::timestamptz else released_at end,
		       withdrawn_at = case when $2::text = 'withdrawn' then $5::timestamptz end,
		       withdrawn_reason = case when $2::text = 'withdrawn' then $3::text else '' end,
		       withdrawn_by = case when $2::text = 'withdrawn' then $4::text else '' end,
		       state_changed_at = $5::timestamptz, state_changed_by = $4::text
		 where id = $1`, id, string(to), reason, by, now)
	return wrap("write version state", err)
}

// checkReleasable refuses to show a release customers could not install: its
// schema migration has not run everywhere, or it is below the security floor.
func checkReleasable(ctx context.Context, tx pgx.Tx, f versionFacts) error {
	var prepared bool
	if err := tx.QueryRow(ctx, `select version_is_prepared($1)`, f.ID).Scan(&prepared); err != nil {
		return wrap("check version prepared", err)
	}
	if !prepared {
		return refuse(codeFailedPrecondition, creatorv1.ReasonNotPreparedOnServer,
			"release %q has a schema migration that has not run on every server hosting the product; prepare it first", f.Label)
	}
	below, err := belowSecurityFloor(ctx, tx, f.ID)
	if err != nil {
		return err
	}
	if below {
		return refuse(codeFailedPrecondition, creatorv1.ReasonBelowSecurityFloor,
			"release %q is older than the product's security floor and could not be installed by anyone", f.Label)
	}
	return nil
}

// checkHideable refuses to take a release away from customers while something
// still depends on it being there.
func checkHideable(ctx context.Context, tx pgx.Tx, f versionFacts) error {
	if f.IsFloor {
		return refuse(codeFailedPrecondition, creatorv1.ReasonIsSecurityFloor,
			"release %q is the security floor of its product; publish a newer security release first", f.Label)
	}
	var open bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from rollouts where to_version_id = $1 and state in ('running', 'paused'))`, f.ID).Scan(&open); err != nil {
		return wrap("check open rollouts", err)
	}
	if open {
		return refuse(codeFailedPrecondition, creatorv1.ReasonRolloutActive,
			"a rollout to release %q is still open; finish or abort it first", f.Label)
	}
	rows, err := tx.Query(ctx, `
		select title from plans where version_id = $1 and not archived and id not like $2 order by created_at, id`,
		f.ID, BotPlanPrefix+"%")
	if err != nil {
		return wrap("list plans of version", err)
	}
	titles, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return wrap("read plans of version", err)
	}
	if len(titles) > 0 {
		return refuse(codeFailedPrecondition, creatorv1.ReasonPlansUseVersion,
			"plan %s still sells release %q; move it to another release first", strings.Join(titles, ", "), f.Label)
	}
	return nil
}

// SetVersionLabel renames a release. The label never decides the order.
func (s *Store) SetVersionLabel(ctx context.Context, req creatorv1.SetVersionLabel) (creatorv1.VersionChanged, error) {
	return s.runLogged(ctx, loggedCommand{Key: req.Key, By: req.By, Action: "label", Subject: req.VersionID, Detail: req.Label},
		func(tx pgx.Tx) (creatorv1.VersionChanged, error) {
			f, err := lockVersion(ctx, tx, req.VersionID)
			if err != nil {
				return creatorv1.VersionChanged{}, err
			}
			out := creatorv1.VersionChanged{ID: f.ID, State: f.state()}
			if f.Label == req.Label {
				return out, nil
			}
			var taken bool
			if err := tx.QueryRow(ctx, `select exists (select 1 from product_versions where product_id = $1 and version = $2)`,
				f.Product, req.Label).Scan(&taken); err != nil {
				return out, wrap("check label", err)
			}
			if taken {
				return out, refuse(codeFailedPrecondition, creatorv1.ReasonLabelTaken, "another release of this product is already called %q", req.Label)
			}
			if err := checkFixRename(ctx, tx, f.ID, f.Label, req.Label); err != nil {
				return out, err
			}
			_, err = tx.Exec(ctx, `update product_versions set version = $2 where id = $1`, f.ID, req.Label)
			return out, wrap("rename version", err)
		})
}
