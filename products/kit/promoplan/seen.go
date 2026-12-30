package promoplan

// promo.seen: the bot that shows ad buttons tells the promo bot who was shown
// which. Sending it again changes nothing there. An empty batch says only
// "this bot reports sightings"; a promo bot without the op answers unknown_op.

import "errors"

// OpSeen is the op; body SeenBody, answer empty.
const OpSeen = "promo.seen"

// MaxSeen is the most sightings of one batch.
const MaxSeen = 500

// Seen is one person shown one button.
type Seen struct {
	Button int64 `json:"button"` // PlanButton.ID
	User   int64 `json:"user"`
	At     int64 `json:"at"` // unix ms
}

// SeenBody is the body of OpSeen.
type SeenBody struct {
	Items []Seen `json:"items"`
}

// Validate refuses a batch that is not people and buttons.
func (b SeenBody) Validate() error {
	if len(b.Items) > MaxSeen {
		return errors.New("promoplan: too many sightings")
	}
	for _, s := range b.Items {
		if s.Button <= 0 || s.User <= 0 || s.At <= 0 {
			return errors.New("promoplan: bad sighting")
		}
	}
	return nil
}
