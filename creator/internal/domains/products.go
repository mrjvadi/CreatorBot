package domains

import (
	"context"
	"slices"
)

// Products are the slugs of the products that have a public subscription page,
// the only thing the edge serves. An instance of any other product gets no
// default host, may add no domain and is never certified or routed. Empty
// means no product.
type Products []string

// Serves reports whether instances of the product get web addresses.
func (p Products) Serves(slug string) bool { return slices.Contains(p, slug) }

// ServesProduct is Products.Serves for the configured list.
func (s *Service) ServesProduct(slug string) bool { return s.cfg.Products.Serves(slug) }

// Serves reports whether this instance's product gets web addresses.
func (s *Service) Serves(ctx context.Context, instance string) (bool, error) {
	slug, err := s.store.ProductSlug(ctx, instance)
	if err != nil {
		return false, err
	}
	return s.cfg.Products.Serves(slug), nil
}
