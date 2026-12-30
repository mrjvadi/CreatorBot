package hub

import (
	"errors"
	"net/http"
	"strings"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// A customer's own domains on one bot (edge DESIGN §۵). Owner-only: creator
// checks that the session's person owns the instance and answers "not found"
// otherwise. The hub only normalises the host, passes the person, and turns
// creator's refusals into a stable reason the app translates.

// domainReasons are the refusals creator may give for a domain request.
// Anything else is shown as a generic failure: no internal detail goes out.
var domainReasons = map[string]bool{
	"domains_disabled": true, "invalid_host": true, "host_not_allowed": true,
	"host_taken": true, "already_added": true, "domain_limit": true,
	"default_not_removable": true, "unknown_host": true, "not_a_custom_domain": true,
	"not_active": true, "plan_no_domains": true,
}

func (h *Hub) mountDomains(need func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	h.mux.HandleFunc("GET /api/bots/{instance}/domains", need(h.domains))
	h.mux.HandleFunc("POST /api/bots/{instance}/domains", need(h.domainAdd))
	h.mux.HandleFunc("POST /api/bots/{instance}/domains/{host}/verify", need(h.domainVerify))
	h.mux.HandleFunc("POST /api/bots/{instance}/domains/{host}/main", need(h.domainMain))
	h.mux.HandleFunc("DELETE /api/bots/{instance}/domains/{host}", need(h.domainRemove))
}

func (h *Hub) domains(w http.ResponseWriter, r *http.Request, id int64) {
	h.domainAnswer(w, func() (any, error) {
		l, err := h.cfg.Console.Domains(r.Context(), r.PathValue("instance"), console.User(id))
		if err != nil {
			return nil, err
		}
		if l.Items == nil {
			l.Items = []creatorv1.Domain{}
		}
		return l, nil
	})
}

func (h *Hub) domainAdd(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Host string `json:"host"`
	}
	if !decode(w, r, &req) {
		return
	}
	host, ok := cleanHost(req.Host)
	if !ok {
		failWith(w, http.StatusBadRequest, "That is not a plain domain name", string(errorsv1.CodeInvalidArgument), "invalid_host")
		return
	}
	h.domainAnswer(w, func() (any, error) {
		return h.cfg.Console.DomainAdd(r.Context(), console.User(id), r.PathValue("instance"), host)
	})
}

func (h *Hub) domainVerify(w http.ResponseWriter, r *http.Request, id int64) {
	host, ok := cleanHost(r.PathValue("host"))
	if !ok {
		failWith(w, http.StatusBadRequest, "That is not a plain domain name", string(errorsv1.CodeInvalidArgument), "invalid_host")
		return
	}
	h.domainAnswer(w, func() (any, error) {
		return h.cfg.Console.DomainVerify(r.Context(), console.User(id), r.PathValue("instance"), host)
	})
}

// domainMain makes one active host the address the bot hands out. Only the
// owner may; creator refuses a host that is not active.
func (h *Hub) domainMain(w http.ResponseWriter, r *http.Request, id int64) {
	host, ok := cleanHost(r.PathValue("host"))
	if !ok {
		failWith(w, http.StatusBadRequest, "That is not a plain domain name", string(errorsv1.CodeInvalidArgument), "invalid_host")
		return
	}
	h.domainAnswer(w, func() (any, error) {
		return h.cfg.Console.DomainMain(r.Context(), console.User(id), r.PathValue("instance"), host)
	})
}

func (h *Hub) domainRemove(w http.ResponseWriter, r *http.Request, id int64) {
	host, ok := cleanHost(r.PathValue("host"))
	if !ok {
		failWith(w, http.StatusBadRequest, "That is not a plain domain name", string(errorsv1.CodeInvalidArgument), "invalid_host")
		return
	}
	h.domainAnswer(w, func() (any, error) {
		return h.cfg.Console.DomainRemove(r.Context(), console.User(id), r.PathValue("instance"), host)
	})
}

// domainAnswer is answer, except that a refusal's reason must be one the app
// knows; any other reason is dropped so only a generic message goes out.
func (h *Hub) domainAnswer(w http.ResponseWriter, fn func() (any, error)) {
	v, err := fn()
	if err != nil {
		var e *errorsv1.Error
		if errors.As(err, &e) {
			if reason := errorsv1.Reason(err); !domainReasons[reason] {
				err = errorsv1.New(e.Code, "the platform could not do that")
			}
		}
		h.failFrom(w, err)
		return
	}
	reply(w, http.StatusOK, v)
}

// cleanHost lower-cases and trims a host and refuses anything that is not a
// bare DNS name: a scheme, a path, a port, a wildcard, spaces.
func cleanHost(s string) (string, bool) {
	s = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
	if s == "" || len(s) > 253 || strings.ContainsAny(s, " \t\r\n/:*@?#\\") || !strings.Contains(s, ".") {
		return "", false
	}
	return s, true
}
