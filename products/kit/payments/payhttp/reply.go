package payhttp

import (
	"net/http"

	"github.com/mrjvadi/products/kit/panelapi"
)

func reply(w http.ResponseWriter, code int, v any) { panelapi.Reply(w, code, v) }
