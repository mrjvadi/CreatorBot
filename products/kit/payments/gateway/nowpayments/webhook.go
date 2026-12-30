package nowpayments

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwkit"
)

var errSignature = errors.New("nowpayments: bad notice signature")

// canonical is the body as NOWPayments signs it: keys sorted at every level,
// numbers as written, no HTML escaping.
func canonical(o gwkit.Obj) ([]byte, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]any(o)); err != nil {
		return nil, err
	}
	b := bytes.TrimSuffix(out.Bytes(), []byte("\n"))
	// Go escapes these two always; JSON.stringify does not.
	b = bytes.ReplaceAll(b, []byte(`\u2028`), []byte("\u2028"))
	return bytes.ReplaceAll(b, []byte(`\u2029`), []byte("\u2029")), nil
}

// Webhook reads a signed notice. It only names a payment of an invoice: the
// provider is then asked.
func (c *client) Webhook(r *http.Request, body []byte) (orderID, reference string, signed bool, v gateway.Verdict, err error) {
	notice := gwkit.Parse(body)
	got, herr := hex.DecodeString(r.Header.Get("x-nowpayments-sig"))
	if notice == nil || herr != nil || len(body) > gwkit.MaxBody {
		return "", "", false, v, errSignature
	}
	text, cerr := canonical(notice)
	if cerr != nil {
		return "", "", false, v, errSignature
	}
	mac := hmac.New(sha512.New, []byte(c.secret))
	mac.Write(text)
	if !hmac.Equal(mac.Sum(nil), got) {
		return "", "", false, v, errSignature
	}
	return notice.Text("order_id"), gwkit.ID(notice.Text("payment_id"), idRe), false, v, nil
}
