// faketon is a tiny fake TON indexer for the dev stack. It serves the one
// endpoint creatord's deposit watcher reads, in toncenter API v3's shape:
//
//	GET /api/v3/transactions?account=&start_lt=&limit=&sort=asc
//
// and lets the e2e driver put transfers on its "chain":
//
//	POST /_admin/transfer  {"value":"1000000000","comment":"TP-...","bounced":false}
//
// Every transfer goes to the one DEPOSIT_RAW account ("0:<hex>"); a query for
// any other account gets an empty list. Logical times come from the clock, so
// they keep rising across restarts and a persisted cursor never ends up ahead
// of the chain.
//
//	GET /api/v3/addressInformation?address=   {"balance","last_transaction_lt","status"}
//	POST /_admin/balance  {"balance":"0"} | {"reset":true}
//
// The balance is what the transfers add up to, less FEE_NANO per transfer (what
// a real account pays to receive), plus an offset the e2e driver can set to
// make the chain hold less (or more) than the ledger expects. Dev only.
package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type server struct {
	deposit string
	mu      sync.Mutex
	lastLT  int64
	txs     []map[string]any
	sum     int64 // nanoton received, fees already taken off
	fee     int64 // taken off every transfer
	offset  int64 // added by /_admin/balance
}

func (s *server) nextLT() int64 {
	lt := time.Now().UnixMicro()
	if lt <= s.lastLT {
		lt = s.lastLT + 1
	}
	s.lastLT = lt
	return lt
}

type transfer struct {
	Value   string `json:"value"`
	Comment string `json:"comment"`
	Bounced bool   `json:"bounced"`
	Aborted bool   `json:"aborted"`
}

func (s *server) add(t transfer) (string, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lt := s.nextLT()
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(lt))
	sum := sha256.Sum256(append([]byte("faketon"), b[:]...))
	hash := base64.StdEncoding.EncodeToString(sum[:])
	in := map[string]any{
		"source":      "0:" + strings.Repeat("ab", 32),
		"destination": s.deposit,
		"value":       t.Value,
		"bounce":      true,
		"bounced":     t.Bounced,
	}
	if t.Comment != "" {
		in["opcode"] = "0x00000000"
		in["message_content"] = map[string]any{"decoded": map[string]any{"@type": "text_comment", "type": "text_comment", "comment": t.Comment}}
	}
	if n, err := strconv.ParseInt(t.Value, 10, 64); err == nil && n > 0 {
		s.sum += n - min(n, s.fee)
	}
	s.txs = append(s.txs, map[string]any{
		"hash": hash, "lt": strconv.FormatInt(lt, 10), "now": time.Now().Unix(), "finality": "finalized",
		"description": map[string]any{"aborted": t.Aborted, "compute_ph": map[string]any{"skipped": false, "success": !t.Aborted}},
		"in_msg":      in,
	})
	return hash, lt
}

func (s *server) transactions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	out := []map[string]any{}
	if q.Get("account") == s.deposit {
		start, _ := strconv.ParseInt(q.Get("start_lt"), 10, 64)
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 || limit > 100 {
			limit = 100
		}
		s.mu.Lock()
		for _, t := range s.txs {
			lt, _ := strconv.ParseInt(t["lt"].(string), 10, 64)
			if lt >= start && len(out) < limit {
				out = append(out, t)
			}
		}
		s.mu.Unlock()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"transactions": out})
}

func (s *server) transfer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var t transfer
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&t); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if n, err := strconv.ParseInt(t.Value, 10, 64); err != nil || n < 0 {
		http.Error(w, "value must be nanoton digits", http.StatusBadRequest)
		return
	}
	hash, lt := s.add(t)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"hash": hash, "lt": lt})
}

// addressInformation answers toncenter v3's GET /addressInformation for the
// deposit account (any other account is uninitialised with nothing on it).
func (s *server) addressInformation(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"balance": "0", "last_transaction_lt": nil, "status": "uninit"}
	if r.URL.Query().Get("address") == s.deposit {
		s.mu.Lock()
		out["balance"] = strconv.FormatInt(max(0, s.sum+s.offset), 10)
		out["status"] = "active"
		if s.lastLT > 0 {
			out["last_transaction_lt"] = strconv.FormatInt(s.lastLT, 10)
		}
		s.mu.Unlock()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// setBalance makes the chain hold exactly the given nanoton (or undoes that).
func (s *server) setBalance(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var b struct {
		Balance string `json:"balance"`
		Reset   bool   `json:"reset"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&b); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if b.Reset {
		s.offset = 0
	} else if n, err := strconv.ParseInt(b.Balance, 10, 64); err == nil && n >= 0 {
		s.offset = n - s.sum
	} else {
		http.Error(w, "balance must be nanoton digits", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"balance": strconv.FormatInt(max(0, s.sum+s.offset), 10)})
}

func (s *server) mux() *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	m.HandleFunc("/api/v3/transactions", s.transactions)
	m.HandleFunc("/api/v3/addressInformation", s.addressInformation)
	m.HandleFunc("/_admin/transfer", s.transfer)
	m.HandleFunc("/_admin/balance", s.setBalance)
	return m
}

func main() {
	dep := os.Getenv("DEPOSIT_RAW")
	if dep == "" {
		log.Fatal("DEPOSIT_RAW is required")
	}
	s := &server{deposit: dep, fee: 1_000_000} // 0.001 TON per transfer
	if v := os.Getenv("FEE_NANO"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			log.Fatal("FEE_NANO must be nanoton digits")
		}
		s.fee = n
	}
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	log.Printf("faketon listening on %s", addr)
	log.Fatal((&http.Server{Addr: addr, Handler: s.mux(), ReadHeaderTimeout: 5 * time.Second}).ListenAndServe())
}
