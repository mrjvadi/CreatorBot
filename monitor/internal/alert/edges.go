package alert

import (
	"strconv"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
)

// The problems of the edge servers, as creator knows them.
const (
	KindEdge     = "edge"      // an edge stopped answering
	KindEdgeKey  = "edge_key"  // a tunnel key was replaced
	KindEdgeCert = "edge_cert" // a certificate is about to end
	KindEdgeDNS  = "edge_dns"  // a DNS record is not as it must be
	KindEdgeExit = "edge_exit" // bots' requests have no edge to leave from
	// Payment calls an edge keeps for a bot (edge/SPEC-PAYMENT-INBOX.md).
	KindEdgeInbox = "edge_inbox" // one has waited too long
	KindEdgeLost  = "edge_lost"  // one was given up
	KindEdgeFull  = "edge_full"  // one could not be kept
)

// waitTooLong is how long a kept payment call may wait before it is a problem.
const waitTooLong = 15 * time.Minute

// keyNews is how long a replaced tunnel key stays an open alert.
const keyNews = 24 * time.Hour

// edgeKind reports a kind that is judged from creator's answer.
func edgeKind(kind string) bool { return kind == KindEdge || strings.HasPrefix(kind, KindEdge+"_") }

func (r *Result) edges(w World) {
	h := w.Edges
	if h == nil {
		r.EdgesUnknown = true
		return
	}
	for _, e := range h.Edges {
		r.inbox(w.Now, e)
		args := map[string]string{"name": e.Name, "address": e.Address}
		if e.State == creatorv1.EdgeNotAnswering {
			r.add(KindEdge, KindEdge+":"+e.ID, monitorv1.SeverityUrgent, args)
		}
		if recent(w.Now, e.KeyChanged) {
			r.add(KindEdgeKey, KindEdgeKey+":"+e.ID, monitorv1.SeverityImportant, args)
		}
	}
	if recent(w.Now, h.MainKeyChanged) {
		r.add(KindEdgeKey, KindEdgeKey+":main", monitorv1.SeverityUrgent, map[string]string{"name": "", "address": ""})
	}
	for _, rec := range h.Records {
		r.record(rec)
	}
	if c := h.Certificate; c.Host != "" {
		r.add(KindEdgeCert, KindEdgeCert+":"+c.Host, monitorv1.SeverityImportant,
			map[string]string{"host": c.Host, "date": c.Expires.UTC().Format(time.DateOnly)})
	}
	if h.NoExit > 0 {
		r.add(KindEdgeExit, KindEdgeExit, monitorv1.SeverityUrgent,
			map[string]string{"count": strconv.FormatInt(Rounded(int64(h.NoExit)), 10)})
	}
}

// inbox raises the problems of the payment calls an edge keeps, naming the
// bot's address and the time so that the owner can look at the gateway.
func (r *Result) inbox(now time.Time, e creatorv1.EdgeHealthItem) {
	in := e.Inbox
	if in == nil {
		return
	}
	raise := func(kind string, severity monitorv1.Severity, host string, at time.Time) {
		r.add(kind, kind+":"+e.ID, severity, map[string]string{"name": e.Name, "host": host,
			"time": at.UTC().Format("2006-01-02 15:04 UTC")})
	}
	if in.Waiting > 0 && now.Sub(in.Oldest) > waitTooLong {
		raise(KindEdgeInbox, monitorv1.SeverityImportant, in.OldestHost, in.Oldest)
	}
	if recent(now, in.LastGivenUp) {
		raise(KindEdgeLost, monitorv1.SeverityUrgent, in.LastGivenUpHost, in.LastGivenUp)
	}
	if recent(now, in.LastRefused) {
		raise(KindEdgeFull, monitorv1.SeverityImportant, in.LastRefusedHost, in.LastRefused)
	}
}

// record raises a DNS record that is not as it must be, saying which addresses
// to take out and which to add. One that could not be looked up only holds an
// alert already open.
func (r *Result) record(rec creatorv1.DNSRecord) {
	unknown := rec.State == "unknown"
	r.Conditions = append(r.Conditions, Condition{
		Key: KindEdgeDNS + ":" + rec.Name + ":" + rec.Type, Kind: KindEdgeDNS, Severity: monitorv1.SeverityImportant, Keep: unknown,
		Args: map[string]string{"name": rec.Name, "type": rec.Type,
			"remove": without(rec.Seen, rec.Want), "add": without(rec.Want, rec.Seen)},
	})
}

// without lists what is in a and not in b, "-" when nothing is.
func without(a, b []string) string {
	have := map[string]bool{}
	for _, x := range b {
		have[x] = true
	}
	var out []string
	for _, x := range a {
		if !have[x] {
			out = append(out, x)
		}
	}
	if len(out) == 0 {
		return "-"
	}
	return strings.Join(out, ", ")
}

func recent(now, at time.Time) bool { return !at.IsZero() && now.Sub(at) < keyNews }
