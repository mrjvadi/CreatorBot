package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// shared is the module whose statements run on the tables of every product.
const shared = "products/kit"

type database struct {
	module string
	conn   *pgx.Conn
}

type server struct {
	dsn, root string
	admin     *pgx.Conn
	ready     map[string]*pgx.Conn
}

func connect(ctx context.Context, dsn, root string) (*server, error) {
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, err
	}
	return &server{dsn: dsn, root: root, admin: c, ready: map[string]*pgx.Conn{}}, nil
}

func (s *server) close(ctx context.Context) {
	for name, c := range s.ready {
		_ = c.Close(ctx)
		_, _ = s.admin.Exec(ctx, `drop database if exists `+dbName(name))
	}
	_ = s.admin.Close(ctx)
}

func dbName(module string) string {
	return "int4guard_" + strings.NewReplacer("/", "_", "-", "_").Replace(module)
}

// databases are the ones a module's statements run on; none for a module
// without migrations.
func (s *server) databases(ctx context.Context, module string) ([]database, error) {
	modules := []string{module}
	if module == shared {
		dirs, _ := filepath.Glob(filepath.Join(s.root, "products", "*", "go.mod"))
		modules = nil
		for _, d := range dirs {
			if m := filepath.Join("products", filepath.Base(filepath.Dir(d))); !strings.Contains(m, "-lane-") {
				modules = append(modules, m)
			}
		}
	}
	var out []database
	for _, m := range modules {
		c, err := s.migrated(ctx, m)
		if err != nil {
			return nil, err
		}
		if c != nil {
			out = append(out, database{m, c})
		}
	}
	return out, nil
}

func (s *server) migrated(ctx context.Context, module string) (*pgx.Conn, error) {
	if c := s.ready[module]; c != nil {
		return c, nil
	}
	var files []string
	for _, dir := range []string{"migrations", "internal/store/migrations"} {
		f, _ := filepath.Glob(filepath.Join(s.root, module, dir, "0*.sql"))
		files = append(files, f...)
	}
	if len(files) == 0 {
		return nil, nil
	}
	sort.Strings(files)
	if _, err := s.admin.Exec(ctx, `create database `+dbName(module)); err != nil {
		return nil, err
	}
	cfg, err := pgx.ParseConfig(s.dsn)
	if err != nil {
		return nil, err
	}
	cfg.Database = dbName(module)
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	s.ready[module] = c
	for _, f := range files {
		sql, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		if _, err := c.PgConn().Exec(ctx, string(sql)).ReadAll(); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
	}
	return c, nil
}

// parameters lists (from 0) the parameters Postgres reads as 32 bits or less.
func parameters(ctx context.Context, dbs []database, sql string) ([]int, error) {
	var failed error
	for _, db := range dbs {
		d, err := db.conn.Prepare(ctx, "", sql)
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		var out []int
		for i, oid := range d.ParamOIDs {
			switch oid {
			case pgtype.Int4OID, pgtype.Int4ArrayOID, pgtype.Int2OID, pgtype.Int2ArrayOID:
				out = append(out, i)
			}
		}
		return out, nil
	}
	return nil, failed
}
