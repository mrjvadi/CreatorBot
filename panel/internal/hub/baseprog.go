package hub

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/mrjvadi/panel/internal/baseprog"
)

func (h *Hub) baseProgServices(w http.ResponseWriter, r *http.Request, _ int64) {
	out := struct {
		Items    []baseprog.Service         `json:"items"`
		State    string                     `json:"state"`
		Offers   map[string]*baseprog.Offer `json:"offers,omitempty"`
		AdminURL string                     `json:"admin_url,omitempty"`
		Services []serviceAccessView        `json:"services"`
	}{Items: []baseprog.Service{}, State: "disabled", AdminURL: h.cfg.BaseProgAdminURL}
	if h.cfg.BaseProgDiscovery != nil {
		items, err := h.cfg.BaseProgDiscovery(r.Context())
		if err != nil {
			out.State = "unavailable"
		} else {
			out.Items, out.State = items, "available"
			if h.cfg.PanelAuth != nil {
				out.Offers = make(map[string]*baseprog.Offer)
				for _, item := range items {
					if _, read := out.Offers[item.Name]; read {
						continue
					}
					offer, err := baseprog.ReadOffer(r.Context(), h.cfg.PanelAuth, item.Name)
					if err != nil {
						fail(w, http.StatusServiceUnavailable, "could not read API configuration")
						return
					}
					out.Offers[item.Name] = offer
				}
			}
		}
	}
	out.Services = h.serviceAccessViews(r.Context(), out.Items, out.State == "available")
	reply(w, http.StatusOK, out)
}

func (h *Hub) baseProgOffer(w http.ResponseWriter, r *http.Request, _ int64) {
	if h.cfg.BaseProgDiscovery == nil || h.cfg.PanelAuth == nil {
		fail(w, http.StatusServiceUnavailable, "API configuration is unavailable")
		return
	}
	service := r.PathValue("service")
	items, err := h.cfg.BaseProgDiscovery(r.Context())
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "baseProg discovery is unavailable")
		return
	}
	if !slices.ContainsFunc(items, func(item baseprog.Service) bool { return item.Name == service && len(item.Endpoints) > 0 }) {
		fail(w, http.StatusNotFound, "API service not found")
		return
	}
	var offer baseprog.Offer
	if !decode(w, r, &offer) {
		return
	}
	if err := offer.Validate(); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	payload, err := json.Marshal(offer)
	if err != nil || h.cfg.PanelAuth.Set(r.Context(), baseprog.OfferKey(service), string(payload), 0) != nil {
		fail(w, http.StatusServiceUnavailable, "could not save API configuration")
		return
	}
	reply(w, http.StatusOK, offer)
}
