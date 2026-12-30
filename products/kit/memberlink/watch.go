package memberlink

import (
	"context"

	"github.com/mrjvadi/products/kit/link"
)

// Watch wraps the pairing store the panel routes write to, so a pairing the
// owner adds or removes reaches the peers at once instead of at the next
// periodic read.
func (h *Hub) Watch(s link.Store) link.Store { return watched{Store: s, hub: h} }

type watched struct {
	link.Store
	hub *Hub
}

func (w watched) Put(ctx context.Context, p link.NewPair, in link.Issued) (link.Pair, error) {
	out, err := w.Store.Put(ctx, p, in)
	if err == nil {
		w.hub.changed()
	}
	return out, err
}

func (w watched) Confirm(ctx context.Context, address string) (link.Pair, error) {
	out, err := w.Store.Confirm(ctx, address)
	if err == nil {
		w.hub.changed()
	}
	return out, err
}

func (w watched) Delete(ctx context.Context, address string) error {
	err := w.Store.Delete(ctx, address)
	if err == nil {
		w.hub.changed()
	}
	return err
}
