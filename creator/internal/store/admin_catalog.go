package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/creator/internal/catalog"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

func (s *Store) AdminCatalog(ctx context.Context) ([]creatorv1.AdminCatalogProduct, error) {
	rows, err := s.pool.Query(ctx, "select id, slug, title, description, archived from products order by title, id")
	if err != nil {
		return nil, wrap("list catalog products", err)
	}
	defer rows.Close()
	items, err := pgx.CollectRows(rows, pgx.RowToStructByNameLax[creatorv1.AdminCatalogProduct])
	if err != nil {
		return nil, wrap("read catalog products", err)
	}
	for i := range items {
		item := &items[i]
		versions, err := s.pool.Query(ctx, `
			select v.id, v.version from product_versions v
			join products p on p.id = v.product_id
			left join product_versions f on f.id = p.security_floor_version_id
			where v.product_id = $1 and v.released and version_is_prepared(v.id)
			  and (f.id is null or not release_before(v.id, f.id))
			order by release_key(v.id) desc, v.id desc`, item.ID)
		if err != nil {
			return nil, wrap("list catalog versions", err)
		}
		item.Versions, err = pgx.CollectRows(versions, pgx.RowToStructByName[creatorv1.CatalogVersion])
		if err != nil {
			return nil, wrap("read catalog versions", err)
		}
		plans, err := s.pool.Query(ctx, `
			select p.id, p.title, p.free, p.price_minor, p.price_asset, p.term_days,
				p.renewable, p.grace_period_days, v.version, coalesce(p.max_domains, -1), p.archived, p.server_tags, coalesce(p.max_per_user, 0), p.region, p.traffic_bytes
			from plans p join product_versions v on v.id = p.version_id
			where p.product_id = $1 and p.id not like 'pkgbot:%' order by p.archived, p.created_at, p.id`, item.ID)
		if err != nil {
			return nil, wrap("list catalog plans", err)
		}
		item.Plans, err = pgx.CollectRows(plans, func(row pgx.CollectableRow) (creatorv1.AdminCatalogPlan, error) {
			var p creatorv1.AdminCatalogPlan
			var region string
			err := row.Scan(&p.ID, &p.Title, &p.Free, &p.Price.Minor, &p.Price.Asset, &p.TermDays,
				&p.Renewable, &p.GraceDays, &p.Version, &p.MaxDomains, &p.Archived, &p.ServerTags, &p.MaxPerUser, &region, &p.TrafficBytes)
			p.Region = region
			if p.Free {
				p.PlatformSlots = 1
			}
			return p, err
		})
		if err != nil {
			return nil, wrap("read catalog plans", err)
		}
	}
	return items, nil
}

func (s *Store) CreateCatalogPlan(ctx context.Context, plan catalog.Plan) error {
	minor, asset := priceColumns(plan.Price, plan.Free)
	return s.inTx(ctx, func(tx pgx.Tx) error {
		// Serialize eligibility checks with changes to this product's security floor.
		var product string
		if err := tx.QueryRow(ctx, "select id from products where id = $1 for update", plan.Product).Scan(&product); err != nil {
			return wrap("lock catalog product", err)
		}
		var exists, identical bool
		err := tx.QueryRow(ctx, `
			select exists(select 1 from plans where id = $1),
			       exists(select 1 from plans where id = $1 and product_id = $2 and version_id = $3
			           and title = $4 and price_minor = $5 and price_asset = $6 and free = $7
			           and term_days = $8 and renewable = $9 and grace_period_days = $10
			           and max_domains is not distinct from $11
			           and server_tags = $12 and max_per_user is not distinct from $13 and traffic_bytes = $14)`,
			plan.ID, plan.Product, plan.Version, plan.Title, minor, asset, plan.Free,
			plan.Term.Days, plan.Renewable, plan.GracePeriodDays, plan.MaxDomains,
			tagsOrEmpty(plan.ServerTags), plan.MaxPerUser, plan.TrafficBytes).Scan(&exists, &identical)
		if err != nil {
			return wrap("check existing catalog plan", err)
		}
		if exists {
			if !identical {
				return ErrConflict
			}
			return nil
		}
		if err := checkCatalogVersion(ctx, tx, string(plan.Version), product); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			insert into plans (id, product_id, version_id, title, price_minor, price_asset, free,
				term_days, renewable, grace_period_days, created_at, max_domains, server_tags, max_per_user, traffic_bytes)
			values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
			plan.ID, plan.Product, plan.Version, plan.Title, minor, asset, plan.Free,
			plan.Term.Days, plan.Renewable, plan.GracePeriodDays, plan.CreatedAt, plan.MaxDomains, tagsOrEmpty(plan.ServerTags), plan.MaxPerUser, plan.TrafficBytes)
		return wrap("insert catalog plan", err)
	})
}

func checkCatalogVersion(ctx context.Context, tx pgx.Tx, version, product string) error {
	var eligible bool
	err := tx.QueryRow(ctx, `
		select exists(select 1 from product_versions
			where id = $1 and product_id = $2 and released and version_is_prepared(id))`, version, product).Scan(&eligible)
	if err != nil {
		return wrap("check catalog version", err)
	}
	below, err := belowSecurityFloor(ctx, tx, version)
	if err != nil {
		return err
	}
	if !eligible || below {
		return fmt.Errorf("%w: choose a published and prepared version", ErrInvalid)
	}
	return nil
}

func (s *Store) SetCatalogVisibility(ctx context.Context, kind, id string, archived bool) error {
	if kind == "product" {
		tag, err := s.pool.Exec(ctx, "update products set archived = $2 where id = $1", id, archived)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return wrap("set product visibility", err)
	}
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var version, product string
		err := tx.QueryRow(ctx, `
			select p.version_id, p.product_id from plans p join products pr on pr.id = p.product_id
			where p.id = $1 for update of pr, p`, id).Scan(&version, &product)
		if err != nil {
			return wrap("lock catalog plan", err)
		}
		if !archived {
			if err := checkCatalogVersion(ctx, tx, version, product); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, "update plans set archived = $2 where id = $1", id, archived)
		return wrap("set plan visibility", err)
	})
}

// tagsOrEmpty keeps a nil tag list from becoming SQL NULL (the columns are
// not null and an empty list is the real answer).
func tagsOrEmpty(t []string) []string {
	if t == nil {
		return []string{}
	}
	return t
}
