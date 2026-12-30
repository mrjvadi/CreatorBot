// webprobe is a TEST PRODUCT for the dev stack. It is NOT a real product and
// is never sold. It obeys product/v1 (FromEnv, /healthz, exit codes) and has
// a public page and an admin page, so the custom-domain path can be proven:
// the edge must reach the public port and never the admin one.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

func main() { os.Exit(run()) }

func run() int {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	inst, err := productv1.FromEnv()
	if err != nil {
		log.Error("configuration", "err", err)
		return productv1.ExitConfigInvalid
	}
	if inst.PublicAddr == "" {
		log.Error("configuration", "err", productv1.EnvPublicAddr+" is required")
		return productv1.ExitConfigInvalid
	}
	log.Info("starting webprobe (devstack test product)", "instance", inst.InstanceID, "public_url", inst.PublicURL)

	health := http.NewServeMux()
	health.HandleFunc(productv1.HealthPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	pub := http.NewServeMux()
	pub.HandleFunc("/link", func(w http.ResponseWriter, _ *http.Request) {
		// A generated subscription link: built from PRODUCT_PUBLIC_URL only.
		_, _ = w.Write([]byte(inst.PublicURL + "/sub/abc"))
	})
	pub.HandleFunc("/sub/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("sub " + r.URL.Path))
	})
	pub.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"page":                "public",
			"public_url":          inst.PublicURL,
			"host":                r.Host,
			"instance":            inst.InstanceID,
			"x_platform_instance": r.Header.Get("X-Platform-Instance"),
			"xff":                 r.Header.Get("X-Forwarded-For"),
			"x_forwarded_host":    r.Header.Get("X-Forwarded-Host"),
			"forwarded":           r.Header.Get("Forwarded"),
		})
	})

	admin := http.NewServeMux()
	admin.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ADMIN-PAGE-SECRET"))
	})

	srvs := []*http.Server{
		{Addr: inst.HealthAddr, Handler: health},
		{Addr: inst.PublicAddr, Handler: pub},
	}
	if inst.AdminAddr != "" {
		srvs = append(srvs, &http.Server{Addr: inst.AdminAddr, Handler: admin})
	}
	errc := make(chan error, len(srvs))
	for _, s := range srvs {
		s.ReadHeaderTimeout = 5 * time.Second
		go func(s *http.Server) { errc <- s.ListenAndServe() }(s)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	select {
	case err := <-errc:
		log.Error("server", "err", err)
		return productv1.ExitFailure
	case <-sig:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, s := range srvs {
		if err := s.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Warn("shutdown", "err", err)
		}
	}
	return productv1.ExitOK
}
