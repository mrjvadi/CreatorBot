package panelapi

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/mrjvadi/products/kit/pgstore"
)

// StoreFail answers a store failure every panel knows with a short code the
// app translates; the error's text stays in the log. A product handles its own
// errors first.
func StoreFail(w http.ResponseWriter, log *slog.Logger, err error) {
	switch {
	case errors.Is(err, pgstore.ErrNotFound):
		Fail(w, http.StatusNotFound, "not_found")
	case errors.Is(err, pgstore.ErrConflict):
		Fail(w, http.StatusConflict, "conflict")
	case errors.Is(err, pgstore.ErrInvalid):
		Fail(w, http.StatusBadRequest, "invalid")
	default:
		log.Warn("panel request failed", "err", err)
		Fail(w, http.StatusInternalServerError, "internal")
	}
}
