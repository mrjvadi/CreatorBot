// Package nats implements ports.Notifier and a subscriber using NATS JetStream.
package nats

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/platform-sdk-go/identity"
)

// Config تنظیمات اتصال به NATS.
type Config struct {
	URL string // nats://localhost:4222
	// اختیاری — برای auth
	Username string
	Password string
	// Name نام این connection در NATS monitoring — پیش‌فرض "creatorbot"
	Name string
}

// Client یک wrapper روی NATS connection است.
type Client struct {
	nc *nats.Conn
	js jetstream.JetStream

	// signer and registry are this process's own identity and the public
	// keys it trusts (LAW-SECCLOSE-01). Every publish and request is signed
	// with the process's own key; every delivery is verified against the
	// registry and refused unsigned, forged, replayed or mis-claimed.
	// There is no shared secret on this bus either.
	signer   *identity.Signer
	registry identity.Registry
	replay   *identity.ReplayCache
}

// sign wraps data for subject under this process's own key.
func (c *Client) sign(subject string, data []byte) ([]byte, error) {
	env, err := c.signer.Sign(subject, data, identity.DefaultTTL, time.Now())
	if err != nil {
		return nil, fmt.Errorf("nats: sign %s: %w", subject, err)
	}
	return json.Marshal(env)
}

// verify unwraps one delivery for subject, refusing anything unsigned,
// forged, replayed or claiming another identity.
func (c *Client) verify(subject string, data []byte) ([]byte, error) {
	var env identity.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("nats: unsigned delivery on %s refused", subject)
	}
	signer, err := identity.Verify(c.registry, subject, env, c.replay, time.Now())
	if err != nil {
		return nil, err
	}
	if err := identity.CheckClaim(signer, env.Payload); err != nil {
		return nil, err
	}
	return env.Payload, nil
}

// New اتصال به NATS برقرار می‌کند.
func New(cfg Config) (*Client, error) {
	name := cfg.Name
	if name == "" {
		name = "creatorbot"
	}
	opts := []nats.Option{
		nats.Name(name),
		nats.ReconnectWait(2 * time.Second),
		nats.MaxReconnects(-1),
	}
	if cfg.Username != "" && cfg.Password != "" {
		opts = append(opts, nats.UserInfo(cfg.Username, cfg.Password))
	}

	// Identity first, fail closed: a legacy manager without its own key and
	// the public registry does not start on the bus at all.
	signer, err := identity.LoadSignerFromEnv()
	if err != nil {
		return nil, err
	}
	registry, err := identity.LoadRegistryFromEnv()
	if err != nil {
		return nil, err
	}
	if _, ok := registry[signer.ID]; !ok {
		return nil, fmt.Errorf("nats: registry does not list this identity %q", signer.ID)
	}

	nc, err := nats.Connect(cfg.URL, opts...)
	if err != nil {
		return nil, fmt.Errorf("nats: connect: %w", err)
	}

	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("nats: jetstream: %w", err)
	}

	return &Client{nc: nc, js: js, signer: signer, registry: registry, replay: identity.NewReplayCache()}, nil
}

// Publish یک پیام JSON به یک subject publish می‌کند.
func (c *Client) Publish(ctx context.Context, subject string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if data, err = c.sign(subject, data); err != nil {
		return err
	}
	_, err = c.js.Publish(ctx, subject, data)
	return err
}

// PublishCore پیام را بدون JetStream (fire-and-forget) publish می‌کند.
func (c *Client) PublishCore(subject string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if data, err = c.sign(subject, data); err != nil {
		return err
	}
	return c.nc.Publish(subject, data)
}

// Subscribe یک handler برای یک subject ثبت می‌کند.
// برای heartbeat و رویدادهای ساده استفاده می‌شود.
// Subscribe به یک subject subscribe می‌کند.
// جهت سادگی فقط error برمی‌گرداند.
func (c *Client) Subscribe(subject string, handler func([]byte)) error {
	_, err := c.nc.Subscribe(subject, func(msg *nats.Msg) {
		body, err := c.verify(msg.Subject, msg.Data)
		if err != nil {
			return // unsigned, forged or replayed: never reaches the handler
		}
		handler(body)
	})
	return err
}

// QueueSubscribe چند instance از یک سرویس می‌توانند روی یک queue باشند.
// هر پیام فقط به یک instance می‌رسد (load balancing).
func (c *Client) QueueSubscribe(subject, queue string, handler func([]byte)) error {
	_, err := c.nc.QueueSubscribe(subject, queue, func(msg *nats.Msg) {
		body, err := c.verify(msg.Subject, msg.Data)
		if err != nil {
			return
		}
		handler(body)
	})
	return err
}

// EnsureStream یک JetStream stream می‌سازد اگه وجود نداشته باشد.
func (c *Client) EnsureStream(ctx context.Context, name string, subjects []string) error {
	_, err := c.js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:      name,
		Subjects:  subjects,
		Retention: jetstream.LimitsPolicy,
		MaxAge:    24 * time.Hour,
		Storage:   jetstream.FileStorage,
	})
	return err
}

// JetStream برگرداندن JetStream برای استفاده مستقیم.
func (c *Client) JetStream() jetstream.JetStream { return c.js }

// NC برگرداندن connection خام.
func (c *Client) NC() *nats.Conn { return c.nc }

// Close اتصال را می‌بندد.
func (c *Client) Close() { c.nc.Close() }

// ── Dead Letter Queue ──────────────────────────────────────

const DLQSubject = "errors.dlq"

// DLQMessage پیامی که به DLQ رفته.
type DLQMessage struct {
	OriginalSubject string `json:"original_subject"`
	Payload         []byte `json:"payload"`
	Error           string `json:"error"`
	Attempts        int    `json:"attempts"`
	Timestamp       int64  `json:"timestamp"`
}

// PublishToDLQ پیام fail شده را به DLQ ارسال می‌کند.
func (c *Client) PublishToDLQ(subject string, payload []byte, err error, attempts int) {
	msg := DLQMessage{
		OriginalSubject: subject,
		Payload:         payload,
		Error:           err.Error(),
		Attempts:        attempts,
		Timestamp:       time.Now().Unix(),
	}
	c.PublishCore(DLQSubject, msg)
}

// SubscribeWithRetry با retry و DLQ subscribe می‌کند.
// maxRetries: تعداد تلاش مجدد قبل از ارسال به DLQ
func (c *Client) SubscribeWithRetry(subject string, maxRetries int, handler func([]byte) error) error {
	err := c.Subscribe(subject, func(data []byte) {
		var lastErr error
		for attempt := 1; attempt <= maxRetries; attempt++ {
			if lastErr = handler(data); lastErr == nil {
				return // موفق
			}
			if attempt < maxRetries {
				time.Sleep(time.Duration(attempt) * 500 * time.Millisecond)
			}
		}
		// همه تلاش‌ها ناموفق → DLQ
		c.PublishToDLQ(subject, data, lastErr, maxRetries)
	})
	return err
}

// ══════════════════════════════════════════════════════════════
// Request / Reply (sync) — برای ارتباط درخواست-پاسخ بین سرویس‌ها
// از NATS core استفاده می‌کند (نه JetStream) چون sync و سریع است.
// ══════════════════════════════════════════════════════════════

// Request یک پیام JSON می‌فرستد و منتظر پاسخ می‌ماند.
// out باید یک pointer باشد تا پاسخ در آن unmarshal شود.
// اگر responder در دسترس نباشد، خطای timeout برمی‌گرداند (نه connection refused).
func (c *Client) Request(ctx context.Context, subject string, payload any, out any, timeout time.Duration) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("nats request: marshal: %w", err)
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}

	if data, err = c.sign(subject, data); err != nil {
		return err
	}
	msg, err := c.nc.Request(subject, data, timeout)
	if err != nil {
		return fmt.Errorf("nats request %q: %w", subject, err)
	}
	body, err := c.verify(identity.ReplySubject(subject), msg.Data)
	if err != nil {
		return fmt.Errorf("nats request %q: reply refused: %w", subject, err)
	}
	msg.Data = body

	// بررسی خطای سمت responder (در header یا body با فیلد error)
	if out != nil {
		if err := json.Unmarshal(msg.Data, out); err != nil {
			return fmt.Errorf("nats request %q: unmarshal reply: %w", subject, err)
		}
	}
	return nil
}

// Respond روی یک subject، درخواست‌ها را گرفته و پاسخ می‌دهد.
// handler داده‌ی درخواست را می‌گیرد و (پاسخ، خطا) برمی‌گرداند.
// اگر خطا برگردد، پاسخ به صورت JSON با فیلد "error" ارسال می‌شود.
func (c *Client) Respond(subject string, handler func(data []byte) (any, error)) error {
	_, err := c.nc.Subscribe(subject, func(msg *nats.Msg) {
		body, verr := c.verify(msg.Subject, msg.Data)
		if verr != nil {
			// Unsigned, forged or replayed: signed generic refusal, no handler.
			out, _ := json.Marshal(map[string]string{"error": "unauthenticated"})
			if out, verr = c.sign(identity.ReplySubject(msg.Subject), out); verr == nil {
				_ = msg.Respond(out)
			}
			return
		}
		resp, herr := handler(body)
		var out []byte
		if herr != nil {
			out, _ = json.Marshal(map[string]string{"error": herr.Error()})
		} else {
			out, _ = json.Marshal(resp)
		}
		if out, verr = c.sign(identity.ReplySubject(msg.Subject), out); verr != nil {
			return
		}
		_ = msg.Respond(out)
	})
	if err != nil {
		return fmt.Errorf("nats respond %q: %w", subject, err)
	}
	return nil
}

// QueueRespond مثل Respond ولی با queue group — برای load balancing
// بین چند instance از یک سرویس (فقط یکی پاسخ می‌دهد).
func (c *Client) QueueRespond(subject, queue string, handler func(data []byte) (any, error)) error {
	_, err := c.nc.QueueSubscribe(subject, queue, func(msg *nats.Msg) {
		body, verr := c.verify(msg.Subject, msg.Data)
		if verr != nil {
			// Unsigned, forged or replayed: signed generic refusal, no handler.
			out, _ := json.Marshal(map[string]string{"error": "unauthenticated"})
			if out, verr = c.sign(identity.ReplySubject(msg.Subject), out); verr == nil {
				_ = msg.Respond(out)
			}
			return
		}
		resp, herr := handler(body)
		var out []byte
		if herr != nil {
			out, _ = json.Marshal(map[string]string{"error": herr.Error()})
		} else {
			out, _ = json.Marshal(resp)
		}
		if out, verr = c.sign(identity.ReplySubject(msg.Subject), out); verr != nil {
			return
		}
		_ = msg.Respond(out)
	})
	if err != nil {
		return fmt.Errorf("nats queue respond %q: %w", subject, err)
	}
	return nil
}
