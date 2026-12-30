package tonwatch

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Tx is one transaction on the deposit account, reduced to what matching needs.
type Tx struct {
	Hash     string // 64 hex digits
	LT       int64
	Now      int64  // unix seconds the transaction was generated
	Finality string // "finalized", "confirmed", ... or "" when the API does not say
	Aborted  bool   // the transaction failed (compute or action phase)
	In       *InMsg // nil for transactions with no inbound message
}

// InMsg is the inbound message of a transaction.
type InMsg struct {
	Source      string // "" for an external message
	Destination string
	Value       int64 // nanoton
	Bounced     bool  // this message is a bounce coming back to us
	Comment     string
	HasComment  bool
}

// Source lists the transactions of one account, oldest first.
type Source interface {
	// Transactions returns up to limit transactions with lt >= startLT, sorted
	// by lt ascending.
	Transactions(ctx context.Context, account Address, startLT int64, limit int) ([]Tx, error)
}

// APIError is a failed call to the TON API.
type APIError struct {
	Status     int
	RetryAfter time.Duration
	Msg        string
}

func (e *APIError) Error() string { return fmt.Sprintf("ton api: status %d: %s", e.Status, e.Msg) }

// Client reads transactions from a toncenter API v3 compatible server.
type Client struct {
	Base   string // e.g. https://toncenter.com/api/v3, no trailing slash
	APIKey string // optional; sent as X-API-Key, never logged
	HTTP   *http.Client
}

const maxBody = 8 << 20

// get performs one GET against the API and returns the body of a 200 answer.
func (c *Client) get(ctx context.Context, path string, q url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.Base, "/")+path+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if c.APIKey != "" {
		req.Header.Set("X-API-Key", c.APIKey)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ton api: %w", redactKey(err, c.APIKey))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("ton api: read body: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		e := &APIError{Status: resp.StatusCode, Msg: truncate(string(body), 200)}
		if s := resp.Header.Get("Retry-After"); s != "" {
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				e.RetryAfter = time.Duration(n) * time.Second
			}
		}
		return nil, e
	}
	return body, nil
}

// Transactions implements Source.
func (c *Client) Transactions(ctx context.Context, account Address, startLT int64, limit int) ([]Tx, error) {
	q := url.Values{}
	q.Set("account", account.Raw())
	q.Set("sort", "asc")
	q.Set("limit", strconv.Itoa(limit))
	q.Set("start_lt", strconv.FormatInt(startLT, 10))
	body, err := c.get(ctx, "/transactions", q)
	if err != nil {
		return nil, err
	}
	return decodeTransactions(body)
}

// AccountState is an account's balance and the logical time of the last
// transaction that produced it.
type AccountState struct {
	Balance int64 // nanoton
	LastLT  int64 // 0 for an account that has never had a transaction
	Status  string
}

// BalanceSource reads an account's current balance.
type BalanceSource interface {
	AccountState(ctx context.Context, account Address) (AccountState, error)
}

// AccountState implements BalanceSource with toncenter v3
// GET /addressInformation?address=...&use_v2=false.
func (c *Client) AccountState(ctx context.Context, account Address) (AccountState, error) {
	q := url.Values{}
	q.Set("address", account.Raw())
	q.Set("use_v2", "false")
	body, err := c.get(ctx, "/addressInformation", q)
	if err != nil {
		return AccountState{}, err
	}
	return decodeAccountState(body)
}

func decodeAccountState(body []byte) (AccountState, error) {
	var w struct {
		Balance string `json:"balance"`
		LastLT  string `json:"last_transaction_lt"`
		Status  string `json:"status"`
	}
	if err := json.Unmarshal(body, &w); err != nil {
		return AccountState{}, fmt.Errorf("ton api: bad json: %w", err)
	}
	bal, err := strconv.ParseInt(w.Balance, 10, 64)
	if err != nil || bal < 0 {
		return AccountState{}, fmt.Errorf("ton api: bad balance %q", w.Balance)
	}
	st := AccountState{Balance: bal, Status: w.Status}
	if w.LastLT != "" {
		if st.LastLT, err = strconv.ParseInt(w.LastLT, 10, 64); err != nil || st.LastLT < 0 {
			return AccountState{}, fmt.Errorf("ton api: bad last_transaction_lt %q", w.LastLT)
		}
	}
	return st, nil
}

func redactKey(err error, key string) error {
	if key == "" {
		return err
	}
	return fmt.Errorf("%s", strings.ReplaceAll(err.Error(), key, "***"))
}

func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// wire is the part of toncenter's v3 answer we read.
type wire struct {
	Transactions []struct {
		Hash        string `json:"hash"`
		LT          string `json:"lt"`
		Now         int64  `json:"now"`
		Finality    string `json:"finality"`
		Description struct {
			Aborted   bool `json:"aborted"`
			ComputePh struct {
				Skipped bool  `json:"skipped"`
				Success *bool `json:"success"`
			} `json:"compute_ph"`
		} `json:"description"`
		InMsg *struct {
			Source      *string `json:"source"`
			Destination string  `json:"destination"`
			Value       string  `json:"value"`
			Bounced     *bool   `json:"bounced"`
			Content     *struct {
				Decoded *struct {
					Type    string `json:"type"`
					Comment string `json:"comment"`
				} `json:"decoded"`
			} `json:"message_content"`
		} `json:"in_msg"`
	} `json:"transactions"`
}

func decodeTransactions(body []byte) ([]Tx, error) {
	var w wire
	if err := json.Unmarshal(body, &w); err != nil {
		return nil, fmt.Errorf("ton api: bad json: %w", err)
	}
	out := make([]Tx, 0, len(w.Transactions))
	for _, t := range w.Transactions {
		h, err := NormalizeHash(t.Hash)
		if err != nil {
			return nil, err
		}
		lt, err := strconv.ParseInt(t.LT, 10, 64)
		if err != nil || lt <= 0 {
			return nil, fmt.Errorf("ton api: bad lt %q", t.LT)
		}
		tx := Tx{Hash: h, LT: lt, Now: t.Now, Finality: t.Finality}
		cp := t.Description.ComputePh
		tx.Aborted = t.Description.Aborted || (!cp.Skipped && cp.Success != nil && !*cp.Success)
		if m := t.InMsg; m != nil {
			in := &InMsg{Destination: m.Destination}
			if m.Source != nil {
				in.Source = *m.Source
			}
			if m.Value != "" {
				v, err := strconv.ParseInt(m.Value, 10, 64)
				if err != nil || v < 0 {
					return nil, fmt.Errorf("ton api: bad value %q", m.Value)
				}
				in.Value = v
			}
			in.Bounced = m.Bounced != nil && *m.Bounced
			if m.Content != nil && m.Content.Decoded != nil && m.Content.Decoded.Type == "text_comment" {
				in.Comment, in.HasComment = m.Content.Decoded.Comment, true
			}
			tx.In = in
		}
		out = append(out, tx)
	}
	return out, nil
}
