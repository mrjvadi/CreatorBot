package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// runtimeRole is the only role this service may run as (LAW-SECCLOSE-04).
const runtimeRole = "creator_app"

// checkRuntimeRole refuses a privileged DSN: the running service must not be
// a superuser, must not bypass row level security, must own no table, and
// must be a member of creator_app. A migration/owner DSN handed to the service by
// mistake fails closed here instead of silently dropping every policy.
func checkRuntimeRole(ctx context.Context, pool *pgxpool.Pool) error {
	var user string
	var super, bypass, member bool
	var owned int
	err := pool.QueryRow(ctx, `
		select current_user, r.rolsuper, r.rolbypassrls,
		       pg_has_role(current_user, $1, 'member'),
		       (select count(*) from pg_tables
		         where schemaname = 'public' and tableowner = current_user)
		  from pg_roles r where r.rolname = current_user`, runtimeRole).
		Scan(&user, &super, &bypass, &member, &owned)
	if err != nil {
		return fmt.Errorf("store: check runtime role: %w", err)
	}
	switch {
	case super:
		return fmt.Errorf("store: refusing to run as superuser %q; use a login in creator_app", user)
	case bypass:
		return fmt.Errorf("store: refusing to run as %q with BYPASSRLS; use a login in creator_app", user)
	case owned > 0:
		return fmt.Errorf("store: refusing to run as table owner %q; use a login in creator_app", user)
	case !member:
		return fmt.Errorf("store: %q is not a member of creator_app", user)
	}
	return nil
}
