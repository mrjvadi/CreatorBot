package creatorv1

import (
	"fmt"
	"strings"
	"time"
)

// Edge servers (edge/SPEC-FLEET.md). creator owns the registry and the
// domain settings; the panel manages them as an operator; edged, the only
// holder of the edge role, asks which edges to dial and reports on them.
const (
	SubjAdminEdges        = "svc.v1.creator.admin.edges"         // AdminRequest → EdgeFleet
	SubjAdminEdgeAdd      = "svc.v1.creator.admin.edge.add"      // EdgeAddRequest → EdgeServer
	SubjAdminEdgeJoin     = "svc.v1.creator.admin.edge.join"     // EdgeJoinRequest → EdgeServer
	SubjAdminEdgeUpdate   = "svc.v1.creator.admin.edge.update"   // EdgeUpdateRequest → EdgeServer
	SubjAdminEdgeRemove   = "svc.v1.creator.admin.edge.remove"   // EdgeRemoveRequest → EdgeServer
	SubjAdminEdgeSettings = "svc.v1.creator.admin.edge.settings" // EdgeSettingsRequest → EdgeSettings

	SubjEdgeNodes  = "svc.v1.creator.edge.nodes"  // EdgeNodesRequest → EdgeNodes
	SubjEdgeReport = "svc.v1.creator.edge.report" // EdgeReport → EdgeReported
	SubjEdgeStay   = "svc.v1.creator.edge.stay"   // EdgeStayRequest → EdgeReported

	// SubjEdgeHealth is what monitord alerts on; only it and operators ask.
	SubjEdgeHealth = "svc.v1.creator.edge.health" // AdminRequest → EdgeHealth

	// EvtEdgesChanged tells edged to ask for the list again now; it also asks
	// on a timer, so a lost event only delays.
	EvtEdgesChanged = "evt.v1.creator.edges"
)

// Reasons (errors/v1 Details["reason"]) of refused edge operations.
const (
	ReasonEdgeInvalid     = "edge_invalid"       // a field is not acceptable
	ReasonEdgeTaken       = "edge_taken"         // the name, address or key is in use
	ReasonEdgeJoinCode    = "edge_join_code"     // not a join code
	ReasonEdgeNotDrained  = "edge_not_drained"   // removing needs draining or a confirmation
	ReasonEdgeNotReady    = "edge_not_ready"     // a setting needed first is missing
	ReasonBaseDomain      = "base_domain"        // not acceptable as the base domain
	ReasonEdgeConfirmBase = "base_domain_in_use" // changing it breaks links: confirm
)

// Edge states.
const (
	EdgeWaiting      = "waiting"       // added, the join code is not in yet
	EdgeConnecting   = "connecting"    // joined, not heard yet
	EdgeConnected    = "connected"     // answering
	EdgeNotAnswering = "not_answering" // joined, silent
	EdgePaused       = "paused"        // the operator stopped its traffic
	EdgeDraining     = "draining"      // being emptied before removal
)

// EdgeServer is one edge as the operator sees it.
type EdgeServer struct {
	ID      string `json:"id"` // e1, e2, ... never used twice
	Name    string `json:"name"`
	Place   string `json:"place"`
	Address string `json:"address"` // its public IP
	State   string `json:"state"`

	SubIn       bool `json:"sub_in"`
	RequestsOut bool `json:"requests_out"`
	Paused      bool `json:"paused"`
	Draining    bool `json:"draining"`

	Version  string    `json:"version,omitempty"`
	RTTMs    int       `json:"rtt_ms,omitempty"`
	LastSeen time.Time `json:"last_seen,omitzero"`
	Created  time.Time `json:"created_at"`

	// Today's traffic (UTC day).
	SubRequests   int64 `json:"sub_requests"`
	SubBytes      int64 `json:"sub_bytes"`
	PanelRequests int64 `json:"panel_requests"`
	// Bots is how many bots are tied to this edge (requests out).
	Bots int `json:"bots"`
	// EgressIP is the address panels see, when it is not Address (a server
	// with several addresses).
	EgressIP string `json:"egress_ip,omitempty"`

	// Inbox is what the edge last said of the payment calls it keeps; nil from
	// an edge that keeps none (an older one) or has not said yet.
	Inbox *EdgeInbox `json:"inbox,omitempty"`

	// Command is what the operator pastes on the server; empty while the
	// main server's key or a setting it needs is unknown.
	Command string `json:"command,omitempty"`
}

// EdgeSettings are the domain settings kept by creator.
type EdgeSettings struct {
	BaseDomain string `json:"base_domain"`
	DomainsOn  bool   `json:"domains_on"`
	Image      string `json:"image"`      // the edgenode image on the edge servers
	ACMEEmail  string `json:"acme_email"` // for certificates
	// MainKey is the main server's public tunnel key, told by edged.
	MainKey string `json:"main_key,omitempty"`
	// RequestsOutOn sends the bots' requests to customers' panels out through
	// the edges. RequestsOutReady says the platform is configured for it.
	RequestsOutOn    bool `json:"requests_out_on"`
	RequestsOutReady bool `json:"requests_out_ready"`
}

// DNSRecord is one record that must exist, beside what the world sees now.
type DNSRecord struct {
	Name string   `json:"name"`
	Type string   `json:"type"` // A or AAAA
	Want []string `json:"want"`
	Seen []string `json:"seen"`
	// State is ok, missing (nothing or too little), wrong (something else is
	// there) or unknown (DNS could not be asked).
	State string `json:"state"`
}

// EdgeFleet is the page.
type EdgeFleet struct {
	Items    []EdgeServer `json:"items"`
	Settings EdgeSettings `json:"settings"`
	Records  []DNSRecord  `json:"records"`
	// Bots is how many bots have a public address.
	Bots     int          `json:"bots"`
	Outgoing EdgeOutgoing `json:"outgoing"`
}

// EdgeOutgoing counts the bots the requests-out switch concerns.
type EdgeOutgoing struct {
	Through int `json:"through"` // running behind an edge
	Pending int `json:"pending"` // still to be changed
	TooOld  int `json:"too_old"` // a release that cannot: still direct
}

type EdgeAddRequest struct {
	Caller  Caller `json:"caller"`
	Name    string `json:"name"`
	Place   string `json:"place"`
	Address string `json:"address"`
}

type EdgeJoinRequest struct {
	Caller Caller `json:"caller"`
	ID     string `json:"id"`
	Code   string `json:"code"` // public key:port
}

// EdgeUpdateRequest changes what is not nil.
type EdgeUpdateRequest struct {
	Caller      Caller  `json:"caller"`
	ID          string  `json:"id"`
	Name        *string `json:"name,omitempty"`
	Place       *string `json:"place,omitempty"`
	Paused      *bool   `json:"paused,omitempty"`
	Draining    *bool   `json:"draining,omitempty"`
	SubIn       *bool   `json:"sub_in,omitempty"`
	RequestsOut *bool   `json:"requests_out,omitempty"`
	// EgressIP, when set to "", goes back to the edge's own address.
	EgressIP *string `json:"egress_ip,omitempty"`
}

type EdgeRemoveRequest struct {
	Caller Caller `json:"caller"`
	ID     string `json:"id"`
	// Confirm removes an edge that is not drained.
	Confirm bool `json:"confirm"`
}

// EdgeSettingsRequest changes what is not nil. Confirm is needed to change or
// switch off a base domain that bots already have addresses on.
type EdgeSettingsRequest struct {
	Caller        Caller  `json:"caller"`
	BaseDomain    *string `json:"base_domain,omitempty"`
	DomainsOn     *bool   `json:"domains_on,omitempty"`
	Image         *string `json:"image,omitempty"`
	ACMEEmail     *string `json:"acme_email,omitempty"`
	RequestsOutOn *bool   `json:"requests_out_on,omitempty"`
	Confirm       bool    `json:"confirm"`
}

// EdgeNodesRequest is edged asking which edges to dial, telling creator its
// public tunnel key.
type EdgeNodesRequest struct {
	Caller  Caller `json:"caller"`
	MainKey string `json:"main_key"`
}

// EdgeNode is what edged needs to serve one edge.
type EdgeNode struct {
	ID        string `json:"id"`
	Address   string `json:"address"`
	Port      int    `json:"port"`
	PublicKey string `json:"public_key"`
	// Serve is false for a paused edge and one whose SUB switch is off.
	Serve bool `json:"serve"`
	// Out is false for a paused edge and one whose requests-out switch is off.
	Out bool `json:"out"`
}

// EdgeExit ties one instance to the edge its outgoing requests leave from.
type EdgeExit struct {
	Instance string `json:"instance"`
	Edge     string `json:"edge"`
	// Address is what the customer's panel sees and may allow.
	Address string `json:"address"`
	// Stay keeps the instance on this address when its edge stops answering.
	Stay bool `json:"stay"`
}

// EdgeStayRequest is an instance's choice, passed on by edged.
type EdgeStayRequest struct {
	Caller   Caller `json:"caller"`
	Instance string `json:"instance"`
	Stay     bool   `json:"stay"`
}

type EdgeNodes struct {
	BotsDomain string     `json:"bots_domain"`
	Edges      []EdgeNode `json:"edges"`
	Exits      []EdgeExit `json:"exits"`
}

// EdgeStatus is what edged knows of one edge; the counts are since the last
// report that creator accepted.
type EdgeStatus struct {
	ID          string `json:"id"`
	Alive       bool   `json:"alive"`
	Version     string `json:"version,omitempty"`
	RTTMs       int    `json:"rtt_ms,omitempty"`
	SubRequests int64  `json:"sub_requests"`
	SubBytes    int64  `json:"sub_bytes"`
	// PanelRequests counts connections to customers' panels.
	PanelRequests int64 `json:"panel_requests"`
	// Inbox is the edge's own count, not a difference since the last report.
	Inbox *EdgeInbox `json:"inbox,omitempty"`
}

// EdgeInbox counts the payment calls an edge keeps while the bot or the main
// server does not answer (edge/SPEC-PAYMENT-INBOX.md).
type EdgeInbox struct {
	Waiting    int       `json:"waiting"`
	Oldest     time.Time `json:"oldest,omitzero"` // when the oldest waiting call came
	OldestHost string    `json:"oldest_host,omitempty"`
	// Delivered and GivenUp count since the edge was installed.
	Delivered       int64     `json:"delivered"`
	GivenUp         int64     `json:"given_up"`
	LastGivenUp     time.Time `json:"last_given_up,omitzero"`
	LastGivenUpHost string    `json:"last_given_up_host,omitempty"`
	// LastRefused is when a call could not be kept (full, or too many).
	LastRefused     time.Time `json:"last_refused,omitzero"`
	LastRefusedHost string    `json:"last_refused_host,omitempty"`
}

type EdgeReport struct {
	Caller Caller       `json:"caller"`
	Edges  []EdgeStatus `json:"edges"`
	// Certificate is the one of a name still served that expires first, and
	// only when that is near enough to mean renewing failed.
	Certificate EdgeCertificate `json:"certificate,omitzero"`
}

// EdgeCertificate is one name's certificate.
type EdgeCertificate struct {
	Host    string    `json:"host"`
	Expires time.Time `json:"expires"`
}

// EdgeHealth is what can be wrong with the edge servers now. It holds facts
// only; the monitor decides what is an alert.
type EdgeHealth struct {
	Edges []EdgeHealthItem `json:"edges"`
	// Records are the DNS records that are not as they must be, or could not
	// be looked up (state "unknown"); none while domains are off.
	Records []DNSRecord `json:"records"`
	// MainKeyChanged is when the main server's tunnel key was last replaced:
	// every edge then needs its command run again.
	MainKeyChanged time.Time       `json:"main_key_changed,omitzero"`
	Certificate    EdgeCertificate `json:"certificate,omitzero"`
	// NoExit counts bots whose requests have no edge to leave from.
	NoExit int `json:"no_exit"`
}

// EdgeHealthItem is one edge as the monitor sees it.
type EdgeHealthItem struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Address    string     `json:"address"`
	State      string     `json:"state"`
	LastSeen   time.Time  `json:"last_seen,omitzero"`
	KeyChanged time.Time  `json:"key_changed,omitzero"`
	Inbox      *EdgeInbox `json:"inbox,omitempty"`
}

type EdgeReported struct {
	Saved bool `json:"saved"`
}

// JoinCode splits "<public key>:<port>".
func JoinCode(code string) (key, port string, err error) {
	code = strings.TrimSpace(code)
	i := strings.LastIndexByte(code, ':')
	if i <= 0 || i == len(code)-1 {
		return "", "", fmt.Errorf("creatorv1: a join code is <key>:<port>")
	}
	return code[:i], code[i+1:], nil
}
