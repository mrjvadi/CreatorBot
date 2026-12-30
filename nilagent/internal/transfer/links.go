package transfer

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/mrjvadi/nilagent/internal/store"
)

// CDN keeps files under public links.
type CDN interface {
	Upload(ctx context.Context, name string, content io.Reader) (id, link string, err error)
	Delete(ctx context.Context, id string) error
}

// Links are the public links people made. The CDN's ids say nothing about who
// owns a file, so this table alone decides who may delete one.
type Links struct {
	Store *store.Store
	CDN   CDN
	Now   func() time.Time
}

// Add uploads a file for a person; days 0 keeps the link for good.
func (l *Links) Add(ctx context.Context, user int64, f File, days int) (store.File, error) {
	in, err := os.Open(f.Path)
	if err != nil {
		return store.File{}, ErrFailed
	}
	defer func() { _ = in.Close() }()
	id, address, err := l.CDN.Upload(ctx, f.Name, in)
	if err != nil {
		return store.File{}, err
	}
	now := l.Now()
	row := store.File{User: user, CDNID: id, URL: address, Name: f.Name, Size: f.Size, Type: f.Type, SourceHost: f.Host, Created: now}
	if days > 0 {
		row.Expires = now.AddDate(0, 0, days)
	}
	if row.ID, err = l.Store.AddFile(ctx, row); err != nil {
		// Without its row nobody could ever delete it.
		_ = l.CDN.Delete(context.WithoutCancel(ctx), id)
		return store.File{}, err
	}
	return row, nil
}

// List are one person's links.
func (l *Links) List(ctx context.Context, user int64) ([]store.File, error) {
	return l.Store.Files(ctx, user)
}

// Delete removes a link of that person; another's is store.ErrNotFound.
func (l *Links) Delete(ctx context.Context, user, id int64) error {
	f, err := l.Store.FileOf(ctx, user, id)
	if err != nil {
		return err
	}
	return l.drop(ctx, f)
}

func (l *Links) drop(ctx context.Context, f store.File) error {
	if err := l.CDN.Delete(ctx, f.CDNID); err != nil {
		return err
	}
	return l.Store.FileGone(ctx, f.ID, l.Now())
}

// DeleteAll removes every link of a person.
func (l *Links) DeleteAll(ctx context.Context, user int64) error {
	for {
		list, err := l.Store.Files(ctx, user)
		if err != nil || len(list) == 0 {
			return err
		}
		for _, f := range list {
			if err := l.drop(ctx, f); err != nil {
				return err
			}
		}
	}
}

// Sweep removes the links that are past their time.
func (l *Links) Sweep(ctx context.Context) error {
	list, err := l.Store.ExpiredFiles(ctx, l.Now(), 50)
	if err != nil {
		return err
	}
	var errs []error
	for _, f := range list {
		errs = append(errs, l.drop(ctx, f))
	}
	return errors.Join(errs...)
}
