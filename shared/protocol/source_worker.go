// This file defines the NATS contract between source-service and
// botmanager. Authentication is the signed per-service identity on the
// transport (LAW-SECCLOSE-01): the adapter verifies the signer and that the
// claimed service_id matches it before any handler runs. No shared secret.
package protocol

const (
	// SubjSourceWorkerRegister — a source-service instance activates a
	// LicenseKey (which account/config to run as) and learns its worker ID.
	// Request/reply. Responder: botmanager.
	SubjSourceWorkerRegister = "source.worker.register"

	// SubjSourceWorkerHeartbeat — periodic liveness ping, worker -> botmanager.
	// Fire-and-forget.
	SubjSourceWorkerHeartbeat = "source.worker.heartbeat"

	// SubjSourceWorkerUpdate — a worker reports a result back, tagged with
	// the correlation ID of whatever instruction produced it (see
	// source-service's internal/task.Envelope.ID). botmanager decides
	// whether/how to relay this to a user-facing bot. Request/reply.
	// Responder: botmanager.
	SubjSourceWorkerUpdate = "source.worker.update"
)

// SourceWorkerRegisterRequest activates a license/config slot for this
// worker instance.
type SourceWorkerRegisterRequest struct {
	ServiceID  string `json:"service_id"`  // "source-service" — same convention as pay/license
	LicenseKey string `json:"license_key"` // identifies which configured Telegram account/instance to activate
}

// SourceWorkerTelegramCreds is the Telegram account a worker should operate
// as, and the key it should encrypt its MTProto session with at rest.
type SourceWorkerTelegramCreds struct {
	AppID      int    `json:"app_id"`
	AppHash    string `json:"app_hash"`
	Phone      string `json:"phone"`
	SessionKey string `json:"session_key"` // base64, AES-256
}

// SourceWorkerRegisterResponse is botmanager's reply to SubjSourceWorkerRegister.
type SourceWorkerRegisterResponse struct {
	Success  bool                      `json:"success"`
	WorkerID string                    `json:"worker_id,omitempty"`
	Telegram SourceWorkerTelegramCreds `json:"telegram,omitempty"`
	Error    string                    `json:"error,omitempty"`
}

// SourceWorkerHeartbeat is published (fire-and-forget) by a worker on
// SubjSourceWorkerHeartbeat.
type SourceWorkerHeartbeat struct {
	ServiceID     string `json:"service_id"`
	WorkerID      string `json:"worker_id"`
	Status        string `json:"status"`
	UptimeSeconds int    `json:"uptime_seconds"`
	Timestamp     int64  `json:"timestamp"`
}

// SourceWorkerUpdateRequest reports a task's real result — possibly
// produced asynchronously, after several steps — back to botmanager.
type SourceWorkerUpdateRequest struct {
	ServiceID string         `json:"service_id"`
	ID        string         `json:"id"`   // matches the originating task.Envelope.ID
	Tags      map[string]any `json:"tags"` // e.g. {"action":"bot_file_ready","archive_file_id":"...",...}
}

// SourceWorkerUpdateResponse is botmanager's reply to SubjSourceWorkerUpdate.
type SourceWorkerUpdateResponse struct {
	Success bool   `json:"success"`
	Error   string `json:"error,omitempty"`
}
