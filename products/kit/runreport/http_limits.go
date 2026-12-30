package runreport

import (
	"net/http"
	"slices"

	"github.com/mrjvadi/products/kit/panelapi"
	"github.com/mrjvadi/products/kit/pgstore"
)

type limitsView struct {
	RunID  string `json:"run_id"`
	Limits Limits `json:"limits"`
}

func (x *routes) reply(w http.ResponseWriter, run Run, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, limitsView{run.ID, run.Limits})
}

// limits answers the live run of a subject, or the last one when it ended.
func (x *routes) limits(w http.ResponseWriter, r *http.Request) {
	subject := r.URL.Query().Get("subject")
	runs, _, err := x.Store.List(r.Context(), subject, 1, 0)
	if err == nil && (subject == "" || len(runs) == 0) {
		err = pgstore.ErrNotFound
	}
	if err != nil {
		fail(w, err)
		return
	}
	x.reply(w, runs[0], nil)
}

func (x *routes) setLimits(w http.ResponseWriter, r *http.Request) {
	var l Limits
	if !panelapi.Decode(w, r, &l) {
		return
	}
	run, err := x.Store.SetLimits(r.Context(), r.URL.Query().Get("subject"), l)
	x.reply(w, run, err)
}

func (x *routes) restart(w http.ResponseWriter, r *http.Request) {
	run, err := x.Store.Restart(r.Context(), r.URL.Query().Get("subject"))
	x.reply(w, run, err)
}

type sectionView struct {
	Key string `json:"key"`
	On  bool   `json:"on"`
}

func (x *routes) settings(w http.ResponseWriter, r *http.Request) {
	v, err := x.visible(r)
	if err != nil {
		fail(w, err)
		return
	}
	items := make([]sectionView, 0, len(Sections()))
	for _, s := range Sections() {
		items = append(items, sectionView{s, v.Has(s)})
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"items": items})
}

func (x *routes) setSetting(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Value string `json:"value"`
	}
	key := r.PathValue("key")
	if !panelapi.Decode(w, r, &b) {
		return
	}
	if !slices.Contains(Sections(), key) || b.Value != "" && b.Value != "0" && b.Value != "1" {
		fail(w, pgstore.ErrInvalid)
		return
	}
	if err := x.Settings.SetSetting(r.Context(), SettingPrefix+key, b.Value); err != nil {
		fail(w, err)
		return
	}
	x.settings(w, r)
}
