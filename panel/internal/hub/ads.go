package hub

import (
	"net/http"
	"strconv"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// The ads service through the hub: a renter's bot category and earnings,
// and the operator's campaigns, categories, pricing and settlements. Off
// unless the console client also speaks ads (Config.Ads).

func (h *Hub) mountAds(need, admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	ads := func(fn func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
		return need(func(w http.ResponseWriter, r *http.Request, id int64) {
			if h.cfg.Ads == nil {
				fail(w, http.StatusServiceUnavailable, "ads is not configured")
				return
			}
			fn(w, r, id)
		})
	}
	adminAds := func(fn func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
		return admin(func(w http.ResponseWriter, r *http.Request, id int64) {
			if h.cfg.Ads == nil {
				fail(w, http.StatusServiceUnavailable, "ads is not configured")
				return
			}
			fn(w, r, id)
		})
	}

	h.mux.HandleFunc("GET /api/ads/categories", ads(func(w http.ResponseWriter, r *http.Request, _ int64) {
		h.answer(w, func() (any, error) { return h.cfg.Ads.Categories(r.Context()) })
	}))
	h.mux.HandleFunc("GET /api/instances/{id}/ads", ads(func(w http.ResponseWriter, r *http.Request, id int64) {
		h.answer(w, func() (any, error) { return h.cfg.Ads.AdsInstance(r.Context(), r.PathValue("id"), console.User(id)) })
	}))
	// No renter endpoint for the category: the operator sets it (AD-03),
	// under /api/admin/instances/{id}/category.
	h.mux.HandleFunc("GET /api/instances/{id}/settlements", ads(func(w http.ResponseWriter, r *http.Request, id int64) {
		h.answer(w, func() (any, error) {
			return h.cfg.Ads.Settlements(r.Context(), r.PathValue("id"), console.User(id), 90)
		})
	}))

	// Advertisers: propose, fund, pause, end. Keys come from the browser so
	// a retried request (a lost answer, a double click) is one campaign and
	// one charge.
	// Which bots carry the platform's buttons, so plan texts can say what a
	// plan gets today. "" when ads cannot say: the page words it neutrally.
	h.mux.HandleFunc("GET /api/ads/platform-mode", ads(func(w http.ResponseWriter, r *http.Request, _ int64) {
		st, err := h.cfg.Ads.AdsSettings(r.Context())
		if err != nil {
			st = adsv1.Settings{}
		}
		reply(w, http.StatusOK, map[string]string{"mode": st.PlatformButtons})
	}))
	h.mux.HandleFunc("GET /api/ads/campaigns", ads(func(w http.ResponseWriter, r *http.Request, id int64) {
		h.answer(w, func() (any, error) { return h.cfg.Ads.MyCampaigns(r.Context(), console.User(id)) })
	}))
	h.mux.HandleFunc("POST /api/ads/campaigns", ads(func(w http.ResponseWriter, r *http.Request, id int64) {
		var req struct {
			ChatID      int64           `json:"chat_id"`
			Title       string          `json:"title"`
			JoinURL     string          `json:"join_url"`
			PricePer100 adsv1.Money     `json:"price_per_100"`
			Key         string          `json:"key"`
			Kind        string          `json:"kind"`
			Creative    *adsv1.Creative `json:"creative"`
			Photo       []byte          `json:"photo"` // base64 in JSON
			Publishers  bool            `json:"publishers"`
			PostHours   int             `json:"post_hours"`
			// An older page sends who makes the link; the member-bot always
			// does, so it and join_url are accepted and ignored.
			JoinLinkSource string `json:"join_link_source"`
		}
		// 1.4 MiB covers a 700 KiB picture in base64 plus the text.
		if !decodeUpTo(w, r, &req, 1<<20+400<<10) {
			return
		}
		h.answer(w, func() (any, error) {
			return h.cfg.Ads.CreateCampaign(r.Context(), adsv1.CreateCampaign{
				User: console.User(id), ChatID: req.ChatID, Title: req.Title, PricePer100: req.PricePer100, Key: req.Key,
				Kind: req.Kind, Creative: req.Creative, Photo: req.Photo, Publishers: req.Publishers, PostHours: req.PostHours,
			})
		})
	}))
	h.mux.HandleFunc("POST /api/ads/campaigns/{cid}/fund", ads(func(w http.ResponseWriter, r *http.Request, id int64) {
		var req struct {
			Amount adsv1.Money `json:"amount"`
			Key    string      `json:"key"`
		}
		cid, ok := campaignID(w, r)
		if !ok || !decode(w, r, &req) {
			return
		}
		h.answer(w, func() (any, error) {
			return h.cfg.Ads.FundCampaign(r.Context(), adsv1.FundCampaign{User: console.User(id), ID: cid, Amount: req.Amount, Key: req.Key})
		})
	}))
	h.mux.HandleFunc("POST /api/ads/campaigns/{cid}/pause", ads(func(w http.ResponseWriter, r *http.Request, id int64) {
		cid, ok := campaignID(w, r)
		if !ok {
			return
		}
		h.answer(w, func() (any, error) { return h.cfg.Ads.PauseCampaign(r.Context(), cid, console.User(id)) })
	}))
	h.mux.HandleFunc("POST /api/ads/campaigns/{cid}/delete", ads(func(w http.ResponseWriter, r *http.Request, id int64) {
		cid, ok := campaignID(w, r)
		if !ok {
			return
		}
		h.answer(w, func() (any, error) { return h.cfg.Ads.DeleteCampaign(r.Context(), cid, console.User(id)) })
	}))
	// Member-bot readiness of a campaign's channel. GET reads (the service
	// caches a minute); POST asks again now. The owner is checked by the
	// service, so another customer's id is "not found".
	h.mux.HandleFunc("GET /api/ads/campaigns/{cid}/readiness", ads(func(w http.ResponseWriter, r *http.Request, id int64) {
		h.readiness(w, r, console.User(id), false)
	}))
	h.mux.HandleFunc("POST /api/ads/campaigns/{cid}/readiness", ads(func(w http.ResponseWriter, r *http.Request, id int64) {
		h.readiness(w, r, console.User(id), true)
	}))
	h.mux.HandleFunc("GET /api/admin/ads/campaigns/{cid}/readiness", adminAds(func(w http.ResponseWriter, r *http.Request, _ int64) {
		h.readiness(w, r, "", false)
	}))
	h.mux.HandleFunc("POST /api/admin/ads/campaigns/{cid}/readiness", adminAds(func(w http.ResponseWriter, r *http.Request, _ int64) {
		h.readiness(w, r, "", true)
	}))
	h.mux.HandleFunc("GET /api/admin/ads/member-pool", adminAds(func(w http.ResponseWriter, r *http.Request, _ int64) {
		h.answer(w, func() (any, error) { return h.cfg.Ads.MemberPool(r.Context()) })
	}))
	// An operator pauses or ends an advertiser's campaign with no user:
	// the service reads that as operator authority.
	h.mux.HandleFunc("POST /api/admin/ads/campaigns/{cid}/pause", adminAds(func(w http.ResponseWriter, r *http.Request, _ int64) {
		cid, ok := campaignID(w, r)
		if !ok {
			return
		}
		h.answer(w, func() (any, error) { return h.cfg.Ads.PauseCampaign(r.Context(), cid, "") })
	}))
	h.mux.HandleFunc("POST /api/admin/ads/campaigns/{cid}/delete", adminAds(func(w http.ResponseWriter, r *http.Request, _ int64) {
		cid, ok := campaignID(w, r)
		if !ok {
			return
		}
		h.answer(w, func() (any, error) { return h.cfg.Ads.DeleteCampaign(r.Context(), cid, "") })
	}))
	h.mux.HandleFunc("POST /api/admin/ads/campaigns/{cid}/decide", adminAds(func(w http.ResponseWriter, r *http.Request, id int64) {
		var req struct {
			Approve bool   `json:"approve"`
			Note    string `json:"note"`
		}
		cid, ok := campaignID(w, r)
		if !ok || !decode(w, r, &req) {
			return
		}
		h.answer(w, func() (any, error) {
			return h.cfg.Ads.DecideCampaign(r.Context(), cid, req.Approve, console.User(id), req.Note)
		})
	}))

	h.mux.HandleFunc("GET /api/admin/ads/stats", adminAds(func(w http.ResponseWriter, r *http.Request, _ int64) {
		h.answer(w, func() (any, error) { return h.cfg.Ads.AdsStats(r.Context()) })
	}))
	h.mux.HandleFunc("GET /api/admin/ads/campaigns", adminAds(func(w http.ResponseWriter, r *http.Request, _ int64) {
		h.answer(w, func() (any, error) { return h.cfg.Ads.Campaigns(r.Context()) })
	}))
	h.mux.HandleFunc("POST /api/admin/ads/campaigns", adminAds(func(w http.ResponseWriter, r *http.Request, _ int64) {
		var c adsv1.Campaign
		if !decode(w, r, &c) {
			return
		}
		h.answer(w, func() (any, error) { return h.cfg.Ads.SaveCampaign(r.Context(), c) })
	}))
	h.mux.HandleFunc("POST /api/admin/ads/categories", adminAds(func(w http.ResponseWriter, r *http.Request, _ int64) {
		var c adsv1.Category
		if !decode(w, r, &c) {
			return
		}
		h.answer(w, func() (any, error) { return h.cfg.Ads.SaveCategory(r.Context(), c) })
	}))
	h.mux.HandleFunc("GET /api/admin/ads/settings", adminAds(func(w http.ResponseWriter, r *http.Request, _ int64) {
		h.answer(w, func() (any, error) { return h.cfg.Ads.AdsSettings(r.Context()) })
	}))
	h.mux.HandleFunc("POST /api/admin/ads/settings", adminAds(func(w http.ResponseWriter, r *http.Request, id int64) {
		var s adsv1.Settings
		if !decode(w, r, &s) {
			return
		}
		h.answer(w, func() (any, error) { return h.cfg.Ads.SaveAdsSettings(r.Context(), s, console.User(id)) })
	}))
	h.mux.HandleFunc("GET /api/admin/ads/settlements", adminAds(func(w http.ResponseWriter, r *http.Request, _ int64) {
		h.answer(w, func() (any, error) { return h.cfg.Ads.Settlements(r.Context(), r.URL.Query().Get("instance"), "", 200) })
	}))
	// Held payouts (AD-07): the operator releases or voids.
	h.mux.HandleFunc("POST /api/admin/ads/settlements/{sid}/release", adminAds(func(w http.ResponseWriter, r *http.Request, _ int64) {
		sid, ok := pathID(w, r, "sid")
		if !ok {
			return
		}
		h.answer(w, func() (any, error) { return h.cfg.Ads.ReleaseSettlement(r.Context(), sid) })
	}))
	h.mux.HandleFunc("POST /api/admin/ads/settlements/{sid}/void", adminAds(func(w http.ResponseWriter, r *http.Request, _ int64) {
		sid, ok := pathID(w, r, "sid")
		if !ok {
			return
		}
		h.answer(w, func() (any, error) { return h.cfg.Ads.VoidSettlement(r.Context(), sid) })
	}))
	h.mux.HandleFunc("POST /api/admin/ads/settle", adminAds(func(w http.ResponseWriter, r *http.Request, _ int64) {
		h.answer(w, func() (any, error) { return h.cfg.Ads.SettleNow(r.Context()) })
	}))
	h.mux.HandleFunc("POST /api/admin/instances/{id}/category", adminAds(func(w http.ResponseWriter, r *http.Request, _ int64) {
		var req struct {
			Category string `json:"category"`
		}
		if !decode(w, r, &req) {
			return
		}
		h.answer(w, func() (any, error) { return h.cfg.Ads.SetCategory(r.Context(), r.PathValue("id"), req.Category, "") })
	}))
}

// campaignID reads {cid}; anything but a positive number is a 400.
func campaignID(w http.ResponseWriter, r *http.Request) (int64, bool) { return pathID(w, r, "cid") }

// pathID reads a positive numeric path value.
func pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		fail(w, http.StatusBadRequest, name+" must be a positive number")
		return 0, false
	}
	return id, true
}

// readiness answers a campaign's member-bot state for user ("" is an
// operator, which the service verifies by the hub's own identity).
func (h *Hub) readiness(w http.ResponseWriter, r *http.Request, user string, recheck bool) {
	cid, ok := campaignID(w, r)
	if !ok {
		return
	}
	h.answer(w, func() (any, error) { return h.cfg.Ads.CampaignReadiness(r.Context(), cid, user, recheck) })
}
