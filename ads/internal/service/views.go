package service

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"

	"github.com/mrjvadi/ads/internal/creative"
	"github.com/mrjvadi/ads/internal/slots"
	"github.com/mrjvadi/ads/internal/store"
)

// View ads. A view campaign has no chat: the product shows its creative once
// per person, reports it, and the first bot to report each (campaign, person)
// on the whole platform is paid, per 100 unique views.

// viewSlots deals the running view campaigns into signed-slot form.
func (s *Service) viewSlots(instance string, campaigns []store.Campaign) []sponsorv1.Slot {
	var running []sponsorv1.Slot
	for _, c := range campaigns {
		if c.Kind != store.KindView || !c.Placeable() {
			continue
		}
		cr, err := creativeOf(c)
		if err != nil {
			s.log.Error("view creative unreadable; not offered", "campaign", c.ID, "err", err)
			continue
		}
		slot := sponsorv1.Slot{Kind: sponsorv1.KindView, CampaignID: c.ID, Text: cr.Text, Entities: cr.Entities, Buttons: cr.Buttons}
		if cr.PhotoSHA != "" {
			if s.cfg.PublicURL == "" {
				continue // a photo ad cannot be shown without somewhere to fetch it from
			}
			slot.PhotoURL = s.cfg.PublicURL + "/m/ads/" + cr.PhotoSHA + ".jpg"
		}
		if slot.Validate() != nil {
			s.log.Error("view creative not showable; not offered", "campaign", c.ID)
			continue
		}
		running = append(running, slot)
	}
	return slots.DealViews(instance, running)
}

func creativeOf(c store.Campaign) (adsv1.Creative, error) {
	var cr adsv1.Creative
	if len(c.Creative) == 0 {
		return cr, errors.New("no creative")
	}
	return cr, json.Unmarshal(c.Creative, &cr)
}

// View answers evt.v1.sponsor.view. It reports whether this report is the one
// that counted. A bot creator does not know is ignored (nobody to pay). A
// report past the bot's caps is recorded flagged: it feeds the trust score
// and is never paid.
func (s *Service) View(ctx context.Context, e sponsorv1.ViewEvent) (bool, error) {
	if err := e.Validate(); err != nil {
		return false, err
	}
	if _, err := s.store.Instance(ctx, e.Instance); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	now := s.now()
	at := e.At
	if at.After(now) {
		at = now // a product's clock is not the ledger's
	}
	load, err := s.store.ViewLoad(ctx, e.Instance, e.UserID, now)
	if err != nil {
		return false, err
	}
	flagged := load.LastMinute >= s.cfg.ViewsPerInstanceMinute || load.UserToday >= s.cfg.ViewsPerUserDay
	return s.store.RecordView(ctx, store.View{Campaign: e.CampaignID, User: e.UserID, Instance: e.Instance,
		MessageID: e.MessageID, At: at, Flagged: flagged})
}

// CreativeGet answers svc.v1.ads.creative.get with a stored photo.
func (s *Service) CreativeGet(ctx context.Context, req adsv1.CreativeGet) (adsv1.CreativeImage, error) {
	if err := s.service(ctx, req.Caller); err != nil {
		return adsv1.CreativeImage{}, err
	}
	if b, err := hex.DecodeString(req.SHA); err != nil || len(b) != 32 {
		return adsv1.CreativeImage{}, fault(CodeInvalidArgument, "sha must be 64 hex characters")
	}
	b, err := s.store.Image(ctx, req.SHA)
	if err != nil {
		return adsv1.CreativeImage{}, s.storeErr("creative", err)
	}
	return adsv1.CreativeImage{ContentType: "image/jpeg", Bytes: b}, nil
}

// prepareCreative validates a proposed view creative, stores its photo and
// returns the creative as it will be saved (with the photo's hash).
func (s *Service) prepareCreative(ctx context.Context, req adsv1.CreateCampaign) ([]byte, error) {
	cr := *req.Creative
	cr.PhotoSHA = ""
	if len(req.Photo) > 0 {
		im, err := creative.Normalise(req.Photo)
		if err != nil {
			return nil, fault(CodeInvalidArgument, "%v", err)
		}
		if err := s.store.SaveImage(ctx, im); err != nil {
			return nil, s.storeErr("save photo", err)
		}
		cr.PhotoSHA = im.SHA
	}
	if err := cr.Validate(); err != nil {
		return nil, fault(CodeInvalidArgument, "%v", err)
	}
	raw, err := json.Marshal(cr)
	if err != nil {
		return nil, fault(CodeInternal, "encode creative: %v", fmt.Sprint(err))
	}
	return raw, nil
}
