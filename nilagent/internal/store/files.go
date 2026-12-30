package store

import (
	"context"
	"fmt"
	"time"
)

// File is a public link of one person.
type File struct {
	ID         int64
	User       int64
	CDNID      string
	URL        string
	Name       string
	Size       int64
	Type       string
	SourceHost string
	Created    time.Time
	// Expires is zero for a link that stays.
	Expires time.Time
}

// maxFiles is how many links are listed.
const maxFiles = 30

// AddFile records a link.
func (s *Store) AddFile(ctx context.Context, f File) (int64, error) {
	var id int64
	var expires *time.Time
	if !f.Expires.IsZero() {
		expires = &f.Expires
	}
	err := s.pool.QueryRow(ctx, `insert into files (user_id, cdn_id, url, name, size, type, source_host, created_at, expires_at)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9) returning id`,
		f.User, f.CDNID, f.URL, f.Name, f.Size, f.Type, f.SourceHost, f.Created, expires).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("store: add file: %w", err)
	}
	return id, nil
}

const fileColumns = `id, user_id, cdn_id, url, name, size, type, source_host, created_at, coalesce(expires_at, 'epoch')`

func (s *Store) queryFiles(ctx context.Context, where string, args ...any) ([]File, error) {
	rows, err := s.pool.Query(ctx, "select "+fileColumns+" from files where deleted_at is null and "+where, args...)
	if err != nil {
		return nil, fmt.Errorf("store: files: %w", err)
	}
	defer rows.Close()
	var out []File
	for rows.Next() {
		var f File
		if err := rows.Scan(&f.ID, &f.User, &f.CDNID, &f.URL, &f.Name, &f.Size, &f.Type, &f.SourceHost, &f.Created, &f.Expires); err != nil {
			return nil, fmt.Errorf("store: files: %w", err)
		}
		if f.Expires.Unix() == 0 {
			f.Expires = time.Time{}
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Files are one person's links, newest first.
func (s *Store) Files(ctx context.Context, user int64) ([]File, error) {
	return s.queryFiles(ctx, "user_id = $1 order by id desc limit $2", user, maxFiles)
}

// FileOf is a link of that person, or ErrNotFound.
func (s *Store) FileOf(ctx context.Context, user, id int64) (File, error) {
	got, err := s.queryFiles(ctx, "user_id = $1 and id = $2", user, id)
	if err != nil || len(got) == 0 {
		if err == nil {
			err = ErrNotFound
		}
		return File{}, err
	}
	return got[0], nil
}

// ExpiredFiles are links past their time.
func (s *Store) ExpiredFiles(ctx context.Context, now time.Time, n int) ([]File, error) {
	return s.queryFiles(ctx, "expires_at <= $1 order by expires_at limit $2", now, n)
}

// FileGone marks a link as removed from the CDN.
func (s *Store) FileGone(ctx context.Context, id int64, now time.Time) error {
	if _, err := s.pool.Exec(ctx, "update files set deleted_at = $2 where id = $1", id, now); err != nil {
		return fmt.Errorf("store: file gone: %w", err)
	}
	return nil
}

// SpendDownload counts one file against the person's day; false when the limit
// is used up. A limit of 0 is none.
func (s *Store) SpendDownload(ctx context.Context, user int64, day string, limit int) (bool, error) {
	tag, err := s.pool.Exec(ctx, `insert into download_days (user_id, day, count) values ($1, $2::date, 1)
		on conflict (user_id) do update set
			day = excluded.day,
			count = case when download_days.day = excluded.day then download_days.count + 1 else 1 end
		where $3::int = 0 or download_days.day <> excluded.day or download_days.count < $3::int`, user, day, limit)
	if err != nil {
		return false, fmt.Errorf("store: spend download: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
