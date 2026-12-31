package traffic

import (
	"testing"
	"time"
)

func TestMeterCountsOnceAndResets(t *testing.T) {
	m := New("inst:1")
	m.Add(100, 50)
	m.Add(-5, 25)
	r, ok := m.Flush(time.Unix(1, 0))
	if !ok || r.DownloadBytes != 100 || r.UploadBytes != 75 || r.Source != "bot" {
		t.Fatalf("report = %+v ok=%v", r, ok)
	}
	rAgain, ok := m.Flush(time.Unix(2, 0))
	if !ok || rAgain.ReportID != r.ReportID {
		t.Fatal("unacked report must be returned again for retry")
	}
	m.Ack(r.ReportID)
	if _, ok := m.Flush(time.Unix(2, 0)); ok {
		t.Fatal("empty flush reported traffic")
	}
	m.Add(1, 0)
	r2, _ := m.Flush(time.Unix(3, 0))
	if r2.ReportID == r.ReportID {
		t.Fatal("report ids repeat; server dedupe would drop real usage")
	}
}
