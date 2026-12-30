package store

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/versionpolicy"
)

// The operator's two commands around automatic fixes: what a release is, and
// whether a product installs fixes by itself.

func kindOf(security, fix bool) creatorv1.VersionKind {
	switch {
	case security:
		return creatorv1.KindSecurity
	case fix:
		return creatorv1.KindFix
	}
	return creatorv1.KindFeature
}

// SetVersionKind sets or corrects a release's kind, until it is released.
func (s *Store) SetVersionKind(ctx context.Context, req creatorv1.SetVersionKind) (creatorv1.VersionChanged, error) {
	kind := req.Kind
	if kind == "" {
		kind = creatorv1.KindFeature
	}
	return s.runLogged(ctx, loggedCommand{Key: req.Key, By: req.By, Action: "kind", Subject: req.VersionID, Detail: string(kind)},
		func(tx pgx.Tx) (creatorv1.VersionChanged, error) {
			f, err := lockVersion(ctx, tx, req.VersionID)
			if err != nil {
				return creatorv1.VersionChanged{}, err
			}
			out := creatorv1.VersionChanged{ID: f.ID, State: f.state()}
			var everReleased, security, fix bool
			if err := tx.QueryRow(ctx, `select released_at is not null, security, fix from product_versions where id = $1`, f.ID).
				Scan(&everReleased, &security, &fix); err != nil {
				return out, wrap("read version kind", err)
			}
			if kindOf(security, fix) == kind {
				return out, nil
			}
			if everReleased {
				return out, refuse(codeFailedPrecondition, creatorv1.ReasonKindLocked, "release %q was already released; its kind is fixed", f.Label)
			}
			if kind == creatorv1.KindFix && !versionpolicy.FixLabel(f.Label) {
				return out, refuse(codeFailedPrecondition, creatorv1.ReasonFixNeedsSemver, "a fix is labelled X.Y.Z, not %q", f.Label)
			}
			_, err = tx.Exec(ctx, `update product_versions set security = $2, fix = $3 where id = $1`,
				f.ID, kind == creatorv1.KindSecurity, kind == creatorv1.KindFix)
			return out, wrap("set version kind", err)
		})
}

// checkFixRename keeps a fix's label meaning what it did: always X.Y.Z, and on
// the same line once it has been released.
func checkFixRename(ctx context.Context, q db, id, from, to string) error {
	var fix, everReleased bool
	if err := q.QueryRow(ctx, `select fix, released_at is not null from product_versions where id = $1`, id).
		Scan(&fix, &everReleased); err != nil {
		return wrap("read version kind", err)
	}
	if !fix {
		return nil
	}
	if !versionpolicy.FixLabel(to) {
		return refuse(codeFailedPrecondition, creatorv1.ReasonFixNeedsSemver, "a fix is labelled X.Y.Z, not %q", to)
	}
	if everReleased && versionpolicy.Line(from) != versionpolicy.Line(to) {
		return refuse(codeFailedPrecondition, creatorv1.ReasonKindLocked, "a released fix stays on its line %s", versionpolicy.Line(from))
	}
	return nil
}

// SetAutoFixes switches a product's automatic fixes.
func (s *Store) SetAutoFixes(ctx context.Context, req creatorv1.SetAutoFixes, now time.Time) (creatorv1.AutoFixesChanged, error) {
	out := creatorv1.AutoFixesChanged{Product: req.Product, Enabled: req.Enabled}
	_, err := s.runLogged(ctx, loggedCommand{Key: req.Key, By: req.By, Action: "auto_fixes", Subject: req.Product,
		Detail: strconv.FormatBool(req.Enabled)},
		func(tx pgx.Tx) (creatorv1.VersionChanged, error) {
			var id string
			err := tx.QueryRow(ctx, `update products set auto_fixes = $2 where slug = $1 returning id`, req.Product, req.Enabled).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return creatorv1.VersionChanged{}, refuse(codeNotFound, "", "product %q not found", req.Product)
			}
			return creatorv1.VersionChanged{ID: id}, wrap("switch automatic fixes", err)
		})
	return out, err
}

// fillFixFacts adds each release's kind and the number of bots a fix reaches,
// and returns the running bots per line.
func fillFixFacts(ctx context.Context, q db, productID string, versions []creatorv1.VersionInfo) ([]creatorv1.VersionLine, error) {
	rows, err := q.Query(ctx, `select id, fix from product_versions where product_id = $1`, productID)
	if err != nil {
		return nil, wrap("read version kinds", err)
	}
	type kind struct {
		ID  string
		Fix bool
	}
	kinds, err := pgx.CollectRows(rows, pgx.RowToStructByPos[kind])
	if err != nil {
		return nil, wrap("read version kinds", err)
	}
	fix := make(map[string]bool, len(kinds))
	for _, k := range kinds {
		fix[k.ID] = k.Fix
	}
	for i := range versions {
		v := &versions[i]
		v.Kind = kindOf(v.Security, fix[v.ID])
		if v.Kind != creatorv1.KindFix || v.State == creatorv1.VersionWithdrawn {
			continue
		}
		bots, err := fixBots(ctx, q, productID, fixRelease{ID: v.ID, Label: v.Version, Artifact: v.ArtifactRef}, nil)
		if err != nil {
			return nil, err
		}
		v.AutoInstall = len(bots)
	}
	return versionLines(versions), nil
}

// versionLines counts the running bots per X.Y line, in the order the lines
// appear in the (newest first) release list, with each line's newest fix.
func versionLines(versions []creatorv1.VersionInfo) []creatorv1.VersionLine {
	var order []string
	running, newest := map[string]int{}, map[string]string{}
	for _, v := range versions {
		line := versionpolicy.Line(v.Version)
		if _, seen := running[line]; !seen {
			order = append(order, line)
		}
		running[line] += v.Running
		if v.Released && v.Kind == creatorv1.KindFix && (newest[line] == "" || versionpolicy.NewerFix(v.Version, newest[line])) {
			newest[line] = v.Version
		}
	}
	out := []creatorv1.VersionLine{}
	for _, line := range order {
		if running[line] > 0 {
			out = append(out, creatorv1.VersionLine{Line: line, Running: running[line], NewestFix: newest[line]})
		}
	}
	return out
}
