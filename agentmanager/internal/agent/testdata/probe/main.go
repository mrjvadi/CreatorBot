// probe is the tiniest possible "product" for the real-Docker tests: static,
// no libc, no shell. It behaves as the image's environment says.
//
//	PROBE_NAME          written to /data/history at start (proves the data directory survives an upgrade)
//	PROBE_MODE          healthy (default) | never (always 503) | exit78 | die (healthy, then exits 1 after 1s)
//	PROBE_MIGRATE_EXIT  exit code of "probe migrate" (default 0)
//	PROBE_MIGRATE_SLEEP seconds "probe migrate" sleeps first
//
// "probe migrate" exits 78 when PRODUCT_MIGRATE_DSN is missing, as a real
// product would.
package main

import (
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "migrate" {
		if os.Getenv("PRODUCT_MIGRATE_DSN") == "" {
			os.Exit(78)
		}
		if s, _ := strconv.Atoi(os.Getenv("PROBE_MIGRATE_SLEEP")); s > 0 {
			time.Sleep(time.Duration(s) * time.Second)
		}
		code, _ := strconv.Atoi(os.Getenv("PROBE_MIGRATE_EXIT"))
		os.Exit(code)
	}

	mode := os.Getenv("PROBE_MODE")
	if mode == "exit78" {
		os.Exit(78)
	}
	if f, err := os.OpenFile("/data/history", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		fmt.Fprintf(f, "%s %s\n", os.Getenv("PROBE_NAME"), os.Getenv("PRODUCT_VERSION"))
		f.Close()
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-stop
		os.Exit(0)
	}()
	if mode == "die" {
		go func() {
			time.Sleep(time.Second)
			os.Exit(1)
		}()
	}

	addr := os.Getenv("PRODUCT_HEALTH_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if mode == "never" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	if err := http.ListenAndServe(addr, mux); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
