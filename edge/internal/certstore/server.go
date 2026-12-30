// Package certstore is certmagic's storage shared by every edge: the files
// stay on the main server and the edges reach them through the tunnel, so a
// name keeps its certificate when it moves to another edge, and a challenge
// started on one edge is answered by whichever one the authority asks.
//
// An edge can read every certificate and key in it (DESIGN.md): it serves
// those names.
package certstore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/caddyserver/certmagic"
)

const (
	prefix   = "/storage/"
	maxValue = 1 << 20
	// leaseFor is how long a lock survives an edge that stopped renewing it.
	leaseFor = time.Minute
)

type lease struct {
	owner string
	until time.Time
}

// Server serves a storage to the edges.
type Server struct {
	storage certmagic.Storage
	now     func() time.Time
	mux     *http.ServeMux

	log *slog.Logger
	// history keeps replaced values; outside the served storage.
	history    string
	maxKeys    int
	maxBytes   int64
	maxHistory int64

	mu     sync.Mutex
	leases map[string]lease
	// writes serialises changes, so what is kept is what was replaced.
	writes sync.Mutex
	used   *usage
}

// maxLeases is how many locks may be held at once.
const maxLeases = 10000

// NewServer serves storage under /storage/. history is the directory replaced
// values are kept in.
func NewServer(storage certmagic.Storage, history string, log *slog.Logger) *Server {
	s := &Server{storage: storage, now: time.Now, mux: http.NewServeMux(), leases: map[string]lease{},
		log: log, history: history, maxKeys: maxKeys, maxBytes: maxBytes, maxHistory: maxHistoryBytes}
	s.mux.HandleFunc("GET "+prefix+"value", s.keyed(s.load))
	s.mux.HandleFunc("PUT "+prefix+"value", s.keyed(s.store))
	s.mux.HandleFunc("DELETE "+prefix+"value", s.keyed(s.remove))
	s.mux.HandleFunc("GET "+prefix+"stat", s.keyed(s.stat))
	s.mux.HandleFunc("GET "+prefix+"list", s.keyed(s.list))
	s.mux.HandleFunc("POST "+prefix+"lock", s.lock)
	s.mux.HandleFunc("DELETE "+prefix+"lock", s.unlock)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// For serves the storage to one edge, naming it in what is logged. Locks and
// limits are shared by all of them.
func (s *Server) For(edge string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), edgeName{}, edge)))
	})
}

// keyed refuses a key that could leave the storage directory.
func (s *Server) keyed(h func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get("key")
		if len(key) > 512 || !fs.ValidPath(key) || key == "." || strings.ContainsAny(key, "\\\x00") {
			http.Error(w, "bad key", http.StatusBadRequest)
			return
		}
		h(w, r, key)
	}
}

func fail(w http.ResponseWriter, err error) {
	if errors.Is(err, fs.ErrNotExist) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if errors.Is(err, errFull) {
		http.Error(w, "storage full", http.StatusInsufficientStorage)
		return
	}
	http.Error(w, "storage failed", http.StatusInternalServerError)
}

func (s *Server) load(w http.ResponseWriter, r *http.Request, key string) {
	v, err := s.storage.Load(r.Context(), key)
	if err != nil {
		fail(w, err)
		return
	}
	_, _ = w.Write(v)
}

func (s *Server) store(w http.ResponseWriter, r *http.Request, key string) {
	v, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxValue))
	if err != nil {
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		return
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	if err := s.put(r.Context(), key, v); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) remove(w http.ResponseWriter, r *http.Request, key string) {
	s.writes.Lock()
	defer s.writes.Unlock()
	if err := s.drop(r.Context(), key); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) stat(w http.ResponseWriter, r *http.Request, key string) {
	info, err := s.storage.Stat(r.Context(), key)
	if err != nil {
		fail(w, err)
		return
	}
	_ = json.NewEncoder(w).Encode(info)
}

func (s *Server) list(w http.ResponseWriter, r *http.Request, key string) {
	keys, err := s.storage.List(r.Context(), key, r.URL.Query().Get("recursive") == "1")
	if err != nil {
		fail(w, err)
		return
	}
	_ = json.NewEncoder(w).Encode(keys)
}

// lock takes or renews a lease; 409 while somebody else holds it.
func (s *Server) lock(w http.ResponseWriter, r *http.Request) {
	name, owner := r.URL.Query().Get("name"), r.URL.Query().Get("owner")
	if name == "" || owner == "" || len(name)+len(owner) > 1024 {
		http.Error(w, "bad lock", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for n, l := range s.leases {
		if now.After(l.until) {
			delete(s.leases, n)
		}
	}
	if held, ok := s.leases[name]; ok && held.owner != owner {
		http.Error(w, "locked", http.StatusConflict)
		return
	}
	if _, held := s.leases[name]; !held && len(s.leases) >= maxLeases {
		http.Error(w, "too many locks", http.StatusInsufficientStorage)
		return
	}
	s.leases[name] = lease{owner: owner, until: now.Add(leaseFor)}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) unlock(w http.ResponseWriter, r *http.Request) {
	name, owner := r.URL.Query().Get("name"), r.URL.Query().Get("owner")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leases[name].owner == owner {
		delete(s.leases, name)
	}
	w.WriteHeader(http.StatusNoContent)
}
