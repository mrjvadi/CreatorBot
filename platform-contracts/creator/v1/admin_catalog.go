package creatorv1

// Panel-only catalog management. The creator service owns all catalog writes.
const (
	SubjAdminCatalog           = "svc.v1.creator.admin.catalog"
	SubjAdminPlanCreate        = "svc.v1.creator.admin.plan.create"
	SubjAdminCatalogVisibility = "svc.v1.creator.admin.catalog.visibility"
)

type AdminCatalogList struct {
	Items []AdminCatalogProduct `json:"items"`
}

type AdminCatalogProduct struct {
	ID          string             `json:"id"`
	Slug        string             `json:"slug"`
	Title       string             `json:"title"`
	Description string             `json:"description"`
	Archived    bool               `json:"archived"`
	Versions    []CatalogVersion   `json:"versions"`
	Plans       []AdminCatalogPlan `json:"plans"`
}

type CatalogVersion struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type AdminCatalogPlan struct {
	Plan
	Archived bool `json:"archived"`

	// ServerTags are the tags a server needs to host this plan (empty: only
	// servers that accept untagged plans). FreeSlots/TotalSlots is the room on
	// the servers that fit it today; NoServer warns that none fits at all.
	Region     string   `json:"region,omitempty"`
	ServerTags []string `json:"server_tags"`
	MaxPerUser int      `json:"max_per_user,omitempty"`
	FreeSlots  int      `json:"free_slots"`
	TotalSlots int      `json:"total_slots"`
	NoServer   bool     `json:"no_server"`
}

type AdminPlanCreate struct {
	Caller     Caller `json:"caller"`
	Key        string `json:"key"`
	Product    string `json:"product"`
	Version    string `json:"version"`
	Title      string `json:"title"`
	Free       bool   `json:"free"`
	PriceMinor int64  `json:"price_minor"`
	TermDays   int    `json:"term_days"`
	Renewable  bool   `json:"renewable"`
	GraceDays  int    `json:"grace_days"`
	MaxDomains *int   `json:"max_domains"`
	// TrafficBytes is entered by the owner when adding the plan; no default.
	TrafficBytes int64 `json:"traffic_bytes"`

	ServerTags []string `json:"server_tags,omitempty"`
	MaxPerUser *int     `json:"max_per_user,omitempty"`
}

type AdminCatalogVisibility struct {
	Caller   Caller `json:"caller"`
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Archived *bool  `json:"archived"`
}

type CatalogChange struct {
	ID string `json:"id"`
}
