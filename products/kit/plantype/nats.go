package plantype

// NATS adapter (owner 2026-12-31): the one transport every bot uses for
// dynamic entitlement. Per-instance identity: the connection authenticates
// with the instance NKey seed when provisioned, the get request is signed
// with the instance Ed25519 key, and ACL (see entitlementissuer) allows
// publish only SubjectGet (+ its inbox) and subscribe only
// SubjectChangedPrefix+own instance_id (+ inbox).

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"
)

// NATSClient adapts a NATS connection to Requester+Subscriber.
type NATSClient struct{ Conn *nats.Conn }

func (c NATSClient) Request(ctx context.Context, subject string, payload []byte) ([]byte, error) {
	if c.Conn == nil {
		return nil, errors.New("plantype: no NATS connection")
	}
	msg, err := c.Conn.RequestWithContext(ctx, subject, payload)
	if err != nil {
		return nil, err
	}
	return msg.Data, nil
}

func (c NATSClient) Subscribe(subject string, handler func(payload []byte)) error {
	if c.Conn == nil {
		return errors.New("plantype: no NATS connection")
	}
	_, err := c.Conn.Subscribe(subject, func(m *nats.Msg) { handler(m.Data) })
	return err
}

// ConnectNATS dials with the per-instance NKey seed when given (provisioning
// sets PRODUCT_NATS_NKEY_SEED); without it the connection is anonymous and
// a correctly ACL'd server will refuse entitlement subjects.
func ConnectNATS(url, nkeySeed string) (*nats.Conn, error) {
	return connectNATS(url, nkeySeed, "")
}

func connectNATS(url, nkeySeed, inboxPrefix string) (*nats.Conn, error) {
	// Plaintext only on loopback (local fake stack); real bus must be TLS.
	if strings.HasPrefix(url, "nats://") && !strings.Contains(url, "127.0.0.1") && !strings.Contains(url, "localhost") && os.Getenv("ENTITLEMENT_ALLOW_PLAIN_NATS") != "1" {
		return nil, errors.New("plantype: NATS must use TLS (tls://) outside loopback")
	}
	opts := []nats.Option{nats.Name("entitlement-instance")}
	if inboxPrefix != "" {
		opts = append(opts, nats.CustomInboxPrefix(inboxPrefix))
	}
	if strings.TrimSpace(nkeySeed) != "" {
		kp, err := nkeys.FromSeed([]byte(strings.TrimSpace(nkeySeed)))
		if err != nil {
			return nil, err
		}
		pub, err := kp.PublicKey()
		if err != nil {
			return nil, err
		}
		opts = append(opts, nats.Nkey(pub, func(nonce []byte) ([]byte, error) { return kp.Sign(nonce) }))
	}
	return nats.Connect(url, opts...)
}

// StartWatchFromEnv connects (NATS_URL) and watches until ctx ends. No
// NATS_URL: returns nil,nil and the plan stays fail-closed free.
func (r *Resolver) StartWatchFromEnv(ctx context.Context, getenv func(string) string) (*nats.Conn, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	url := strings.TrimSpace(getenv("NATS_URL"))
	if url == "" {
		return nil, nil
	}
	if strings.TrimSpace(getenv("PRODUCT_NATS_NKEY_SEED")) == "" && os.Getenv("ENTITLEMENT_ALLOW_ANON_NATS") != "1" {
		return nil, errors.New("plantype: per-instance NKey seed required (PRODUCT_NATS_NKEY_SEED)")
	}
	conn, err := connectNATS(url, getenv("PRODUCT_NATS_NKEY_SEED"), "_INBOX."+r.InstanceID)
	if err != nil {
		return nil, err
	}
	client := NATSClient{Conn: conn}
	// Subscribe synchronously so ACL denial surfaces now, not silently.
	if err := client.Subscribe(SubjectChangedPrefix+r.InstanceID, func(payload []byte) {
		var sc SignedClaim
		if jsonUnmarshal(payload, &sc) == nil {
			_ = r.Apply(sc)
		}
	}); err != nil {
		conn.Close()
		return nil, err
	}
	go func() { _ = r.Watch(ctx, client, nil) }()
	return conn, nil
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }
