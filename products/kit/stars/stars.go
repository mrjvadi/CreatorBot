// Package stars (shared by the products; moved from the uploader) is the Telegram Stars (XTR) plumbing that platform-sdk-go/tg
// does not have yet: sendInvoice, answerPreCheckoutQuery, refundStarPayment,
// and a way to SEE the two updates it needs (pre_checkout_query and
// message.successful_payment), because tg.Update does not decode them.
//
// This is a stop-gap kept inside the lane; it should move to the SDK
// (tg.Update.PreCheckoutQuery, tg.Message.SuccessfulPayment, SendInvoice,
// AnswerPreCheckoutQuery, RefundStarPayment). Facts: BOTAPI_FACTS.md (Stars:
// currency "XTR", provider_token "", refundStarPayment(user_id,
// telegram_payment_charge_id)).
//
// How the updates are seen without touching the SDK: the tg.Client is built
// with an http.Client whose transport is a Sniffer. For getUpdates responses
// only, the Sniffer parses the raw JSON for the two payment shapes, hands them
// to the sink SYNCHRONOUSLY (so Telegram's offset is not acknowledged before
// the payment was recorded), and passes the bytes through untouched.
package stars

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// PreCheckout is a pre_checkout_query: answer within 10 seconds.
type PreCheckout struct {
	ID          string
	FromID      int64
	Currency    string
	TotalAmount int64
	Payload     string
}

// Paid is a successful_payment service message.
type Paid struct {
	FromID      int64
	Currency    string
	TotalAmount int64
	Payload     string
	ChargeID    string // telegram_payment_charge_id
}

// Sink receives the sniffed events. Implemented by the payment service.
type Sink interface {
	OnPreCheckout(ctx context.Context, q PreCheckout)
	OnPaid(ctx context.Context, p Paid)
}

// Sniffer is an http.RoundTripper that reports Stars events seen in getUpdates.
type Sniffer struct {
	Base http.RoundTripper
	sink atomic.Pointer[Sink]
}

// SetSink wires the receiver once the service exists.
func (s *Sniffer) SetSink(k Sink) { s.sink.Store(&k) }

func (s *Sniffer) RoundTrip(req *http.Request) (*http.Response, error) {
	base := s.Base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusOK || !strings.HasSuffix(req.URL.Path, "/getUpdates") {
		return resp, err
	}
	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(raw))
	if k := s.sink.Load(); rerr == nil && k != nil {
		dispatch(req.Context(), *k, raw)
	}
	return resp, nil
}

type rawUpdates struct {
	Result []struct {
		PreCheckout *struct {
			ID   string `json:"id"`
			From struct {
				ID int64 `json:"id"`
			} `json:"from"`
			Cur     string `json:"currency"`
			Total   int64  `json:"total_amount"`
			Payload string `json:"invoice_payload"`
		} `json:"pre_checkout_query"`
		Message *struct {
			From *struct {
				ID int64 `json:"id"`
			} `json:"from"`
			Paid *struct {
				Cur      string `json:"currency"`
				Total    int64  `json:"total_amount"`
				Payload  string `json:"invoice_payload"`
				ChargeID string `json:"telegram_payment_charge_id"`
			} `json:"successful_payment"`
		} `json:"message"`
	} `json:"result"`
}

func dispatch(ctx context.Context, k Sink, raw []byte) {
	// Cheap pre-check: most polls carry neither shape.
	if !bytes.Contains(raw, []byte("pre_checkout_query")) && !bytes.Contains(raw, []byte("successful_payment")) {
		return
	}
	var u rawUpdates
	if json.Unmarshal(raw, &u) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 9*time.Second)
	defer cancel()
	for _, x := range u.Result {
		if x.PreCheckout != nil {
			k.OnPreCheckout(ctx, PreCheckout{ID: x.PreCheckout.ID, FromID: x.PreCheckout.From.ID, Currency: x.PreCheckout.Cur, TotalAmount: x.PreCheckout.Total, Payload: x.PreCheckout.Payload})
		}
		if x.Message != nil && x.Message.Paid != nil && x.Message.From != nil {
			p := x.Message.Paid
			k.OnPaid(ctx, Paid{FromID: x.Message.From.ID, Currency: p.Cur, TotalAmount: p.Total, Payload: p.Payload, ChargeID: p.ChargeID})
		}
	}
}

// API calls the three Stars methods. The token is part of the URL, so
// errors name only the method (like tg.Client).
type API struct {
	token string
	base  string
	http  *http.Client
}

// NewAPI builds a client; base "" means api.telegram.org.
func NewAPI(token, base string, h *http.Client) *API {
	if base == "" {
		base = tg.DefaultBase
	}
	if h == nil {
		h = &http.Client{Timeout: 20 * time.Second}
	}
	return &API{token: token, base: strings.TrimRight(base, "/"), http: h}
}

// call runs one method; out, when not nil, takes the result.
func (c *API) call(ctx context.Context, method string, params, out any) error {
	body, _ := json.Marshal(params)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/bot"+c.token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("stars: %s: build request", method)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("stars: %s: network error", method)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var r struct {
		OK          bool            `json:"ok"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return fmt.Errorf("stars: %s: response is not JSON (HTTP %d)", method, resp.StatusCode)
	}
	if !r.OK {
		return &tg.APIError{Method: method, Code: r.ErrorCode, Description: r.Description}
	}
	if out != nil && json.Unmarshal(r.Result, out) != nil {
		return fmt.Errorf("stars: %s: decode result", method)
	}
	return nil
}

// SendInvoice sends a Stars invoice: currency XTR, empty provider_token, one
// price line. title is 1-32 chars, description 1-255, payload 1-128 bytes.
func (c *API) SendInvoice(ctx context.Context, chatID int64, title, description, payload string, stars int64) error {
	p, err := invoice(title, description, payload, stars)
	if err != nil {
		return err
	}
	p["chat_id"] = chatID
	return c.call(ctx, "sendInvoice", p, nil)
}

// CreateInvoiceLink is the same invoice as a link, for a Mini App's
// openInvoice. The payment updates come to the bot as for a sent invoice.
func (c *API) CreateInvoiceLink(ctx context.Context, title, description, payload string, stars int64) (string, error) {
	p, err := invoice(title, description, payload, stars)
	if err != nil {
		return "", err
	}
	var link string
	if err := c.call(ctx, "createInvoiceLink", p, &link); err != nil {
		return "", err
	}
	return link, nil
}

func invoice(title, description, payload string, stars int64) (map[string]any, error) {
	if stars <= 0 {
		return nil, errors.New("stars: amount must be positive")
	}
	trunc := func(s string, n int) string {
		r := []rune(s)
		if len(r) > n {
			return string(r[:n])
		}
		return s
	}
	return map[string]any{
		"title": trunc(title, 32), "description": trunc(description, 255),
		"payload": payload, "currency": "XTR", "provider_token": "",
		"prices": []map[string]any{{"label": trunc(title, 32), "amount": stars}},
	}, nil
}

// AnswerPreCheckout answers a pre_checkout_query; errMsg is shown to the payer when ok is false.
func (c *API) AnswerPreCheckout(ctx context.Context, id string, ok bool, errMsg string) error {
	p := map[string]any{"pre_checkout_query_id": id, "ok": ok}
	if !ok {
		p["error_message"] = errMsg
	}
	return c.call(ctx, "answerPreCheckoutQuery", p, nil)
}

// RefundStarPayment returns a Stars payment to the payer.
func (c *API) RefundStarPayment(ctx context.Context, userID int64, chargeID string) error {
	return c.call(ctx, "refundStarPayment", map[string]any{"user_id": userID, "telegram_payment_charge_id": chargeID}, nil)
}

// Telegram is the bot's tg.Client with the Stars methods added. It satisfies
// every bot.Telegram extension interface through the embedded *tg.Client.
type Telegram struct {
	*tg.Client
	*API
}
