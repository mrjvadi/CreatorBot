package creatorv1

import "time"

// Account traffic (LAW-TRAFFIC-01). Traffic belongs to the customer account,
// never to one bot: buying or renewing a plan adds that plan's traffic to the
// one account balance, every bot's measured usage is deducted from that same
// balance, and usage is still reported per bot. The purchase section opens
// only after the account passes its balance.
const (
	SubjTrafficReport    = "svc.v1.creator.traffic.report"
	SubjTrafficStatus    = "svc.v1.creator.traffic.status"
	SubjTrafficPurchase  = "svc.v1.creator.traffic.purchase"
	SubjAdminTraffic     = "svc.v1.creator.admin.traffic"
	SubjAdminTrafficEdit = "svc.v1.creator.admin.traffic.edit"
)

// TrafficReport is one measured usage delta from one running project/bot.
// ReportID makes redelivery harmless; the server derives the account from
// the instance, never from a customer field in the report.
type TrafficReport struct {
	Caller   Caller `json:"caller"`
	ReportID string `json:"report_id"`
	Instance string `json:"instance"`
	// Source is "bot" for the project's own measured traffic or "baseprog"
	// for download/upload baseprog measured for its service. A byte is
	// reported by exactly one source, so it is deducted once.
	Source        string    `json:"source"`
	Service       string    `json:"service,omitempty"`
	DownloadBytes int64     `json:"download_bytes"`
	UploadBytes   int64     `json:"upload_bytes"`
	OccurredAt    time.Time `json:"occurred_at"`
}

type TrafficBotUsage struct {
	Instance      string `json:"instance"`
	Product       string `json:"product,omitempty"`
	Title         string `json:"title,omitempty"`
	UsedBytes     int64  `json:"used_bytes"`
	DownloadBytes int64  `json:"download_bytes"`
	UploadBytes   int64  `json:"upload_bytes"`
}

// TrafficStatus is the account truth: total granted, used, remaining.
// Open is true only once usage passes the balance; before that the customer
// console shows no traffic purchase section. PriceSet is false until the
// owner sets the one global fixed TON traffic price and its unit.
type TrafficStatus struct {
	User           string            `json:"user"`
	GrantedBytes   int64             `json:"granted_bytes"`
	UsedBytes      int64             `json:"used_bytes"`
	RemainingBytes int64             `json:"remaining_bytes"`
	OverBytes      int64             `json:"over_bytes"`
	Open           bool              `json:"open"`
	PriceSet       bool              `json:"price_set"`
	PriceNanoTON   int64             `json:"price_nano_ton,omitempty"`
	PriceUnitBytes int64             `json:"price_unit_bytes,omitempty"`
	Bots           []TrafficBotUsage `json:"bots"`
}

type TrafficStatusRequest struct {
	Caller Caller `json:"caller"`
	User   string `json:"user"`
}

// TrafficPurchase buys Units of the one global traffic price into the
// account balance. It is refused while PriceSet is false.
type TrafficPurchase struct {
	Caller Caller `json:"caller"`
	User   string `json:"user"`
	Key    string `json:"key"`
	Units  int64  `json:"units"`
}

type AdminTrafficRequest struct {
	Caller Caller `json:"caller"`
}

// AdminTrafficEdit sets one account's total granted traffic. The change is
// written to the traffic ledger with the operator's reason.
type AdminTrafficEdit struct {
	Caller       Caller `json:"caller"`
	Actor        string `json:"actor"`
	User         string `json:"user"`
	Key          string `json:"key"`
	GrantedBytes int64  `json:"granted_bytes"`
	Reason       string `json:"reason"`
}

type AdminTrafficReport struct {
	Accounts []TrafficStatus `json:"accounts"`
	PriceSet bool            `json:"price_set"`
}
