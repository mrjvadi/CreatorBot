package run

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"
)

// NewServer is an http.Server with the timeouts every product uses.
func NewServer(addr string, h http.Handler, readTimeout time.Duration) *http.Server {
	return &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: readTimeout}
}

// Serve runs srv in the background. When it dies for any reason but a clean
// shutdown it logs and calls onFail (nil: only log). The returned func stops
// it, waiting up to five seconds.
func Serve(log *slog.Logger, name string, srv *http.Server, onFail func()) (shutdown func()) {
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error(name+" server", "err", err)
			if onFail != nil {
				onFail()
			}
		}
	}()
	return func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}
}
