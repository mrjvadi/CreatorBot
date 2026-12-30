package hub

import (
	"net/http"
	"strings"
	"unicode/utf8"

	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// Tags of Telegram accounts (tgagent TAGS.md): a policy and a list of groups
// written once on a tag and shared by every account that carries it.
//
// The protection is exactly that of the tg-accounts routes: a logged-in
// session, same-origin for writes, a platform admin who is ALSO listed in
// TG_ACCOUNTS_OWNERS (403 otherwise), 501 while the owner list is empty, and
// the actor written to the daemon's audit is the session's id, never a field
// of the request. A console that predates tags answers 501 as well.

func (h *Hub) tgTagsEnabled() bool {
	if !h.tgEnabled() {
		return false
	}
	_, ok := h.cfg.Console.(console.TGTagAdmin)
	return ok
}

func (h *Hub) mountTGTags(admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	own := func(fn func(http.ResponseWriter, *http.Request, int64, console.TGTagAdmin)) http.HandlerFunc {
		return admin(func(w http.ResponseWriter, r *http.Request, id int64) {
			if !h.tgTagsEnabled() {
				fail(w, http.StatusNotImplemented, "telegram account tags are not available")
				return
			}
			if !h.isTGOwner(id) {
				fail(w, http.StatusForbidden, "not an owner of telegram accounts")
				return
			}
			fn(w, r, id, h.cfg.Console.(console.TGTagAdmin))
		})
	}
	const base = "/api/admin/tg-tags"
	h.mux.HandleFunc("GET "+base, own(h.tgTagList))
	h.mux.HandleFunc("POST "+base+"/save", own(h.tgTagSave))
	h.mux.HandleFunc("POST "+base+"/accounts", own(h.tgTagAccounts))
	h.mux.HandleFunc("POST "+base+"/{id}/delete", own(h.tgTagDelete))
	h.mux.HandleFunc("POST "+base+"/{id}/retry", own(h.tgTagRetry))
}

func validTagIDList(ids []string) bool {
	if len(ids) > tgagentv1.MaxTagsPerAccount {
		return false
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !tgagentv1.ValidTagID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func tagID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !tgagentv1.ValidTagID(id) {
		failWith(w, http.StatusBadRequest, "bad tag id", "invalid_argument", "bad_tag_id")
		return "", false
	}
	return id, true
}

func (h *Hub) tgTagList(w http.ResponseWriter, r *http.Request, id int64, a console.TGTagAdmin) {
	h.answer(w, func() (any, error) {
		l, err := a.TGTags(r.Context(), id)
		if err != nil {
			return nil, err
		}
		if l.Tags == nil {
			l.Tags = []tgagentv1.TagInfo{}
		}
		for i := range l.Tags {
			t := &l.Tags[i]
			if t.Groups == nil {
				t.Groups = []tgagentv1.TagGroupInfo{}
			}
			for g := range t.Groups {
				if t.Groups[g].Members == nil {
					t.Groups[g].Members = []tgagentv1.JoinState{}
				}
			}
			if t.Accounts == nil {
				t.Accounts = []string{}
			}
			if t.Policy.WriteAllow == nil {
				t.Policy.WriteAllow = []string{}
			}
			if t.Policy.Callers == nil {
				t.Policy.Callers = []string{}
			}
		}
		return l, nil
	})
}

func (h *Hub) tgTagSave(w http.ResponseWriter, r *http.Request, id int64, a console.TGTagAdmin) {
	var body struct {
		ID      string               `json:"id"`
		Version int                  `json:"version"`
		Name    string               `json:"name"`
		Policy  tgagentv1.Policy     `json:"policy"`
		Groups  []tgagentv1.TagGroup `json:"groups"`
	}
	if !decode(w, r, &body) {
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	switch {
	case body.ID != "" && !tgagentv1.ValidTagID(body.ID):
		failWith(w, http.StatusBadRequest, "bad tag id", "invalid_argument", "bad_tag_id")
		return
	case body.ID != "" && body.Version <= 0, body.ID == "" && body.Version != 0:
		failWith(w, http.StatusBadRequest, "version is required to change a tag (and must be 0 to create one)", "invalid_argument", "bad_version")
		return
	case !tgagentv1.ValidTagName(body.Name):
		failWith(w, http.StatusBadRequest, "the tag name must be 1 to 32 characters", "invalid_argument", "bad_name")
		return
	case len(body.Groups) > tgagentv1.MaxTagGroups:
		failWith(w, http.StatusBadRequest, "too many groups", "invalid_argument", "bad_groups")
		return
	}
	if msg := checkPolicy(body.Policy); msg != "" {
		failWith(w, http.StatusBadRequest, msg, "invalid_argument", "bad_policy")
		return
	}
	seen := map[int64]bool{}
	for i, g := range body.Groups {
		body.Groups[i].Title = strings.TrimSpace(g.Title)
		if g.ChatID >= 0 || seen[g.ChatID] || !tgagentv1.ValidAccountName(g.Inviter) || utf8.RuneCountInString(g.Title) > tgagentv1.MaxGroupTitle {
			failWith(w, http.StatusBadRequest, "each group needs a negative chat_id (no repeats), an inviter account name and a short title", "invalid_argument", "bad_groups")
			return
		}
		seen[g.ChatID] = true
	}
	if body.Policy.WriteAllow == nil {
		body.Policy.WriteAllow = []string{}
	}
	if body.Policy.Callers == nil {
		body.Policy.Callers = []string{}
	}
	if body.Groups == nil {
		body.Groups = []tgagentv1.TagGroup{}
	}
	h.answer(w, func() (any, error) {
		return a.TGTagSave(r.Context(), id, console.TGTagSave{ID: body.ID, Version: body.Version, Name: body.Name, Policy: body.Policy, Groups: body.Groups})
	})
}

func (h *Hub) tgTagDelete(w http.ResponseWriter, r *http.Request, id int64, a console.TGTagAdmin) {
	tid, ok := tagID(w, r)
	if !ok {
		return
	}
	var body struct {
		Version int `json:"version"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Version <= 0 {
		failWith(w, http.StatusBadRequest, "version is required", "invalid_argument", "bad_version")
		return
	}
	h.answer(w, func() (any, error) { return a.TGTagDelete(r.Context(), id, tid, body.Version) })
}

func (h *Hub) tgTagAccounts(w http.ResponseWriter, r *http.Request, id int64, a console.TGTagAdmin) {
	var body struct {
		Accounts []string `json:"accounts"`
		Add      []string `json:"add"`
		Remove   []string `json:"remove"`
	}
	if !decode(w, r, &body) {
		return
	}
	if len(body.Accounts) == 0 || len(body.Accounts) > tgagentv1.MaxBulkAccounts {
		failWith(w, http.StatusBadRequest, "choose 1 to 100 accounts", "invalid_argument", "bad_accounts")
		return
	}
	seen := map[string]bool{}
	for _, n := range body.Accounts {
		if !tgagentv1.ValidAccountName(n) || seen[n] {
			failWith(w, http.StatusBadRequest, "bad or repeated account name", "invalid_argument", "bad_accounts")
			return
		}
		seen[n] = true
	}
	if !validTagIDList(body.Add) || !validTagIDList(body.Remove) || len(body.Add)+len(body.Remove) == 0 {
		failWith(w, http.StatusBadRequest, "add/remove must be distinct tag ids, and at least one of them given", "invalid_argument", "bad_tags")
		return
	}
	h.answer(w, func() (any, error) {
		rep, err := a.TGAccountTags(r.Context(), id, body.Accounts, body.Add, body.Remove)
		if err != nil {
			return nil, err
		}
		if rep.Accounts == nil {
			rep.Accounts = []tgagentv1.AccountSummary{}
		}
		for i := range rep.Accounts {
			if rep.Accounts[i].Callers == nil {
				rep.Accounts[i].Callers = []string{}
			}
		}
		return rep, nil
	})
}

func (h *Hub) tgTagRetry(w http.ResponseWriter, r *http.Request, id int64, a console.TGTagAdmin) {
	tid, ok := tagID(w, r)
	if !ok {
		return
	}
	var body struct {
		ChatID  int64  `json:"chat_id"`
		Account string `json:"account"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.ChatID > 0 || (body.Account != "" && !tgagentv1.ValidAccountName(body.Account)) {
		failWith(w, http.StatusBadRequest, "bad chat_id or account", "invalid_argument", "bad_retry")
		return
	}
	h.answer(w, func() (any, error) { return a.TGJoinRetry(r.Context(), id, tid, body.ChatID, body.Account) })
}
