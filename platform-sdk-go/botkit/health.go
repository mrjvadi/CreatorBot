package botkit

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// HealthHandler answers 200 "ok" when every check passes, else 503 with no
// detail (a probe is not a place to leak why).
func HealthHandler(checks ...func(context.Context) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		for _, c := range checks {
			if err := c(ctx); err != nil {
				http.Error(w, "unhealthy", http.StatusServiceUnavailable)
				return
			}
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok"))
	})
}

// ServeHealth serves /healthz on addr until ctx is done, then shuts down
// within a few seconds. It returns nil on a clean stop.
func ServeHealth(ctx context.Context, addr string, checks ...func(context.Context) error) error {
	mux := http.NewServeMux()
	mux.Handle("/healthz", HealthHandler(checks...))
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := srv.Shutdown(sctx); err != nil && !errors.Is(err, context.Canceled) {
			return err
		}
		return nil
	}
}
