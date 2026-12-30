// Command demo serves /api/texts for a made-up VPN shop, in memory and on
// loopback only, so the texts page can be seen without a product.
package main

import (
	"context"
	"embed"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/mrjvadi/products/kit/bottext"
	"github.com/mrjvadi/products/kit/lang"
)

//go:embed lang/*.json
var translations embed.FS

const addr = "127.0.0.1:8971"

func main() {
	if err := run(); err != nil {
		slog.Error("demo", "err", err)
		os.Exit(1)
	}
}

func run() error {
	catalogue, err := lang.New(nil, translations)
	if err != nil {
		return err
	}
	book, err := bottext.New(shop(), bottext.NewMemStore(time.Now), bottext.Options{Catalogue: catalogue, Emoji: func(context.Context) bool { return true }})
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	err = book.Routes(mux, bottext.Access{
		Can:   func(*http.Request) bool { return true },
		Actor: func(*http.Request) int64 { return 1 },
		Audit: func(context.Context, int64, []bottext.AuditEntry) {},
	})
	if err != nil {
		return err
	}
	if err := emojiRoutes(mux); err != nil {
		return err
	}
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	return srv.ListenAndServe()
}
