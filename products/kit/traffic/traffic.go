// Package traffic is the one shared traffic meter for every product bot
// (LAW-TRAFFIC-01). A bot counts only traffic it itself transfers;
// download/upload that baseprog measures for its own services is reported
// by baseprog with source "baseprog", never counted here, so no byte is
// deducted twice from the customer's account balance.
package traffic

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

// Report matches creator's svc.v1.creator.traffic.report contract.
type Report struct {
	ReportID      string    `json:"report_id"`
	Instance      string    `json:"instance"`
	Source        string    `json:"source"`
	DownloadBytes int64     `json:"download_bytes"`
	UploadBytes   int64     `json:"upload_bytes"`
	OccurredAt    time.Time `json:"occurred_at"`
}

// Meter accumulates one instance's own download/upload bytes.
type Meter struct {
	mu       sync.Mutex
	instance string
	boot     string
	seq      int64
	down     int64
	up       int64
	pending  *Report
}

func New(instance string) *Meter {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return &Meter{instance: instance, boot: hex.EncodeToString(b[:])}
}

// Add records transferred bytes. Negative values are ignored: a counter
// never runs backwards.
func (m *Meter) Add(download, upload int64) {
	if download < 0 {
		download = 0
	}
	if upload < 0 {
		upload = 0
	}
	m.mu.Lock()
	m.down += download
	m.up += upload
	m.mu.Unlock()
}

// Flush returns the accumulated report and resets the counter. The report
// id is stable per flush sequence, so a redelivered report is deducted
// once by the server. ok is false when nothing was transferred.
func (m *Meter) Flush(now time.Time) (Report, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pending != nil {
		return *m.pending, true
	}
	if m.down+m.up == 0 {
		return Report{}, false
	}
	m.seq++
	r := Report{
		ReportID:      fmt.Sprintf("traffic:%s:%s:%d", m.instance, m.boot, m.seq),
		Instance:      m.instance,
		Source:        "bot",
		DownloadBytes: m.down,
		UploadBytes:   m.up,
		OccurredAt:    now,
	}
	m.down, m.up = 0, 0
	m.pending = &r
	return r, true
}

// Ack clears the pending report after the server accepted it. Until Ack,
// Flush returns the same report, so a failed send loses nothing and a
// redelivery is deduplicated by report id.
func (m *Meter) Ack(reportID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pending != nil && m.pending.ReportID == reportID {
		m.pending = nil
	}
}
