package hub

import (
	"encoding/json"
	"net/http"

	"github.com/mrjvadi/panel/internal/baseprog"
)

// ── operator keys ──────────────────────────────────────────────────────────

func (h *Hub) adminKeys(w http.ResponseWriter, r *http.Request, _ int64) {
	reply(w, http.StatusOK, map[string]any{"keys": h.cfg.ServiceKeys.OperatorKeys(r.Context())})
}

func (h *Hub) decodeOperatorKey(w http.ResponseWriter, r *http.Request) (baseprog.OperatorKey, bool) {
	var k baseprog.OperatorKey
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := json.NewDecoder(r.Body).Decode(&k); err != nil {
		fail(w, http.StatusBadRequest, "بدنهٔ درخواست معتبر نیست")
		return k, false
	}
	return k, true
}

func keyErrStatus(err error) int {
	if _, ok := err.(*baseprog.RequestError); ok {
		return http.StatusBadRequest
	}
	if ce, ok := err.(*baseprog.CallError); ok {
		if ce.Status >= 500 {
			return http.StatusBadGateway
		}
		return http.StatusBadRequest
	}
	return http.StatusServiceUnavailable
}

func (h *Hub) adminKeySave(w http.ResponseWriter, r *http.Request, _ int64) {
	k, ok := h.decodeOperatorKey(w, r)
	if !ok {
		return
	}
	if err := h.cfg.ServiceKeys.SaveOperator(r.Context(), k); err != nil {
		st := keyErrStatus(err)
		msg := err.Error()
		if st == http.StatusServiceUnavailable {
			msg = "ذخیرهٔ کلید در دسترس نیست"
		}
		fail(w, st, msg)
		return
	}
	reply(w, http.StatusCreated, k)
}

func (h *Hub) adminKeyTest(w http.ResponseWriter, r *http.Request, _ int64) {
	k, ok := h.decodeOperatorKey(w, r)
	if !ok {
		return
	}
	text, rawPreview, err := h.cfg.ServiceKeys.TryOperator(r.Context(), k)
	if err != nil {
		st := keyErrStatus(err)
		fail(w, st, err.Error())
		return
	}
	reply(w, http.StatusOK, map[string]string{"value": text, "raw": rawPreview})
}

func (h *Hub) adminKeyDelete(w http.ResponseWriter, r *http.Request, _ int64) {
	key := r.URL.Query().Get("key")
	if _, ok := baseprog.ParseKey(key); !ok {
		fail(w, http.StatusBadRequest, "کلید نامعتبر است")
		return
	}
	if err := h.cfg.ServiceKeys.DeleteOperator(r.Context(), key); err != nil {
		fail(w, http.StatusServiceUnavailable, "حذف کلید در دسترس نیست")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
