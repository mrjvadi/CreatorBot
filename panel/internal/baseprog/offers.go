package baseprog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/redisx"
)

// Offer holds the operator's draft commercial settings for an API service.
type Offer struct {
	PriceMinor int64  `json:"price_minor_per_1000"`
	PerMinute  int    `json:"requests_per_minute"`
	BaseURL    string `json:"base_url"`
}

type OfferStorage interface {
	Get(context.Context, string) (string, error)
}

func ReadOffer(ctx context.Context, db OfferStorage, service string) (*Offer, error) {
	raw, err := db.Get(ctx, OfferKey(service))
	if errors.Is(err, redisx.ErrNil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var offer Offer
	if err := json.Unmarshal([]byte(raw), &offer); err != nil {
		return nil, err
	}
	return &offer, nil
}

func OfferKey(service string) string { return "baseprog:offer:" + service }

func (o *Offer) Validate() error {
	o.BaseURL = strings.TrimRight(strings.TrimSpace(o.BaseURL), "/")
	u, err := url.Parse(o.BaseURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return fmt.Errorf("enter a valid HTTPS API base URL")
	}
	if o.PriceMinor < 0 || o.PriceMinor > 9007199254740991 || o.PerMinute < 1 || o.PerMinute > 100000 {
		return fmt.Errorf("invalid API price or request limit")
	}
	return nil
}
