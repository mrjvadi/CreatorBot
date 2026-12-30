package promoplan

import (
	"context"

	"github.com/mrjvadi/products/kit/link"
)

// Watch wraps the pairing store the panel routes write to: a pairing that is
// removed takes its ads off at once, and one that is added is pulled without
// waiting for the next minute.
func (p *Puller) Watch(s link.Store) link.Store { return watched{Store: s, p: p} }

type watched struct {
	link.Store
	p *Puller
}

func (w watched) Put(ctx context.Context, pair link.NewPair, in link.Issued) (link.Pair, error) {
	out, err := w.Store.Put(ctx, pair, in)
	if err == nil {
		w.p.changed()
	}
	return out, err
}

func (w watched) Confirm(ctx context.Context, address string) (link.Pair, error) {
	out, err := w.Store.Confirm(ctx, address)
	if err == nil {
		w.p.changed()
	}
	return out, err
}

func (w watched) Delete(ctx context.Context, address string) error {
	err := w.Store.Delete(ctx, address)
	if err == nil {
		w.p.drop(ctx, address)
		w.p.changed()
	}
	return err
}
