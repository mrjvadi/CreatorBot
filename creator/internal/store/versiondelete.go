package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// Deleting a release for real is allowed only while nothing ever referenced
// it. The database is the judge: the delete is tried inside a savepoint and a
// foreign-key refusal (an instance, plan, subscription, purchase, rollout,
// migration, notice, a floor) means "used", so a table added later that
// points at product_versions protects it without anyone remembering to list
// it here. A used release is withdrawn instead.

const foreignKeyViolation = "23503"

// DeleteVersion deletes an unused release, or withdraws a used one.
func (s *Store) DeleteVersion(ctx context.Context, req creatorv1.DeleteVersion, now time.Time) (creatorv1.VersionChanged, error) {
	reason := strings.TrimSpace(req.Reason)
	return s.runLogged(ctx, loggedCommand{Key: req.Key, By: req.By, Action: "delete", Subject: req.VersionID, Detail: reason},
		func(tx pgx.Tx) (creatorv1.VersionChanged, error) {
			f, err := lockVersion(ctx, tx, req.VersionID)
			if err != nil {
				return creatorv1.VersionChanged{}, err
			}
			used, err := tryDelete(ctx, tx, f.ID)
			if err != nil {
				return creatorv1.VersionChanged{}, err
			}
			if !used {
				return creatorv1.VersionChanged{ID: f.ID, Outcome: creatorv1.OutcomeDeleted}, nil
			}
			if f.state() == creatorv1.VersionWithdrawn {
				return creatorv1.VersionChanged{ID: f.ID, State: creatorv1.VersionWithdrawn, Outcome: creatorv1.OutcomeWithdrawn}, nil
			}
			out, err := applyState(ctx, tx, f.ID, creatorv1.VersionWithdrawn, reason, req.By, now)
			out.Outcome = creatorv1.OutcomeWithdrawn
			return out, err
		})
}

// tryDelete deletes the release; used is true when something references it.
func tryDelete(ctx context.Context, tx pgx.Tx, id string) (used bool, err error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return false, wrap("begin delete", err)
	}
	if _, err := sp.Exec(ctx, `delete from product_versions where id = $1`, id); err != nil {
		_ = sp.Rollback(ctx)
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == foreignKeyViolation {
			return true, nil
		}
		return false, wrap("delete version", err)
	}
	return false, wrap("delete version", sp.Commit(ctx))
}

// MovePlanVersion makes a plan sell another released release of its product.
// Bots already running keep their release (subscriptions pin the release they
// were sold); only new purchases and renewals follow the plan.
func (s *Store) MovePlanVersion(ctx context.Context, req creatorv1.MovePlanVersion) (creatorv1.VersionChanged, error) {
	return s.runLogged(ctx, loggedCommand{Key: req.Key, By: req.By, Action: "plan_version", Subject: req.PlanID, Detail: req.VersionID},
		func(tx pgx.Tx) (creatorv1.VersionChanged, error) {
			var current, product string
			err := tx.QueryRow(ctx, `
				select p.version_id, p.product_id from plans p join products pr on pr.id = p.product_id
				 where p.id = $1 and p.id not like $2 for update of pr, p`, req.PlanID, BotPlanPrefix+"%").Scan(&current, &product)
			if errors.Is(err, pgx.ErrNoRows) {
				return creatorv1.VersionChanged{}, refuse(codeNotFound, "", "plan %q not found", req.PlanID)
			}
			if err != nil {
				return creatorv1.VersionChanged{}, wrap("lock plan", err)
			}
			out := creatorv1.VersionChanged{ID: req.PlanID}
			if current == req.VersionID {
				return out, nil
			}
			if err := checkCatalogVersion(ctx, tx, req.VersionID, product); err != nil {
				return out, refuse(codeFailedPrecondition, creatorv1.ReasonNotReleased,
					"release %q is not a released, prepared release of this plan's product", req.VersionID)
			}
			_, err = tx.Exec(ctx, `update plans set version_id = $2 where id = $1`, req.PlanID, req.VersionID)
			return out, wrap("move plan to version", err)
		})
}
