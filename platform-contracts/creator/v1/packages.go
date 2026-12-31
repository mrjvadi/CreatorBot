package creatorv1

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Resource packages (creator/PACKAGES.md). A customer buys a package (bots,
// RAM, CPU; TON or free) and creates bots inside it until a limit is hit.
//
//	svc.v1.creator.package.catalog          CatalogRequest → PackageCatalog
//	svc.v1.creator.package.buy              PackageBuyRequest → PackageOrder
//	svc.v1.creator.packages                 ForUser → PackageList
//	svc.v1.creator.package.renew            PackageRef (+Key) → PackageOrder
//	svc.v1.creator.package.renewal.cancel   PackageRef → Package
//	svc.v1.creator.package.renewal.resume   PackageRef → Package
//	svc.v1.creator.package.bot.create       PackageBotRequest → Purchase
//	svc.v1.creator.package.bot.remove       PackageBotRemoveRequest → PackageBotRemoved
//	svc.v1.creator.admin.package.plans      AdminRequest → PackagePlanList
//	svc.v1.creator.admin.package.plan.create AdminPackagePlanCreate → CatalogChange
//	svc.v1.creator.admin.user.packages      AdminUserPackagesRequest → PackageList
//
// Archiving a package plan reuses AdminCatalogVisibility with Kind
// "package_plan".
const (
	SubjPackageCatalog       = "svc.v1.creator.package.catalog"
	SubjPackageBuy           = "svc.v1.creator.package.buy"
	SubjPackages             = "svc.v1.creator.packages"
	SubjPackageRenew         = "svc.v1.creator.package.renew"
	SubjPackageRenewalCancel = "svc.v1.creator.package.renewal.cancel"
	SubjPackageRenewalResume = "svc.v1.creator.package.renewal.resume"
	SubjPackageBotCreate     = "svc.v1.creator.package.bot.create"
	SubjPackageBotRemove     = "svc.v1.creator.package.bot.remove"

	SubjAdminPackagePlans      = "svc.v1.creator.admin.package.plans"
	SubjAdminPackagePlanCreate = "svc.v1.creator.admin.package.plan.create"
	SubjAdminUserPackages      = "svc.v1.creator.admin.user.packages"
)

// Stable refusal reasons (errors/v1 Details["reason"]) for creating a bot in a
// package. ReasonServerFull is deliberately not the customer's fault: "our
// servers are full", try later.
const (
	ReasonPackageBots       = "package_bots_limit"
	ReasonPackageRAM        = "package_ram_limit"
	ReasonPackageCPU        = "package_cpu_limit"
	ReasonPackageExpired    = "package_expired"
	ReasonProductNotAllowed = "product_not_allowed"
	ReasonServerFull        = "server_full"

	// ReasonPackageManaged: renewing or cancelling one bot of a package is
	// refused; the package renews and cancels as a whole.
	ReasonPackageManaged = "package_renews_together"
)

// PackageProduct names a product a package allows.
type PackageProduct struct {
	ID    string `json:"id"`
	Slug  string `json:"slug"`
	Title string `json:"title"`
}

// PackagePlan is a package for sale. Quota numbers are accounting: each bot
// counts for its product's QuotaMB/QuotaCPU whatever it really uses.
type PackagePlan struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Free      bool   `json:"free"`
	Price     Money  `json:"price"` // TON; zero when free
	TermDays  int    `json:"term_days"`
	Renewable bool   `json:"renewable"`
	GraceDays int    `json:"grace_days"`

	MaxBots int `json:"max_bots"`
	// TrafficBytes is added to the customer's account balance on buy/renew.
	TrafficBytes int64 `json:"traffic_bytes"`
	RAMMB        int   `json:"ram_mb"`
	CPUMillis    int   `json:"cpu_millis"`

	// Products are the allowed products; empty with AllProducts true is "any".
	Products    []PackageProduct `json:"products"`
	AllProducts bool             `json:"all_products"`

	// MaxPerUser is how many live packages of this plan one customer may hold
	// (0 = no limit): the free package is one per user.
	MaxPerUser int `json:"max_per_user,omitempty"`

	// Full: no server that fits this package has room right now (S4).
	Full bool `json:"full,omitempty"`

	// Operator view: tags, archived flag and the room those tags give.
	ServerTags []string `json:"server_tags,omitempty"`
	Archived   bool     `json:"archived,omitempty"`
	FreeSlots  int      `json:"free_slots,omitempty"`
	TotalSlots int      `json:"total_slots,omitempty"`
	NoServer   bool     `json:"no_server,omitempty"`
}

type PackageCatalog struct {
	Plans []PackagePlan `json:"plans"`

	// ProductQuotas lists what each product counts per bot (accounting).
	ProductQuotas []ProductQuota `json:"product_quotas,omitempty"`
}

type ProductQuota struct {
	Product   string `json:"product"` // slug
	Title     string `json:"title"`
	QuotaMB   int    `json:"quota_mb"`
	CPUMillis int    `json:"cpu_millis"`
}

type PackagePlanList struct {
	Items         []PackagePlan  `json:"items"`
	ProductQuotas []ProductQuota `json:"product_quotas,omitempty"`
}

// PackageBot is one bot inside a package.
type PackageBot struct {
	Instance string `json:"instance"`
	PublicID string `json:"public_id,omitempty"`
	Title    string `json:"title"`
	Username string `json:"username"`
	Product  string `json:"product"` // slug
	Observed string `json:"observed"`
	QuotaMB  int    `json:"quota_mb"`
	// Creating is true while the bot is still being built.
	Creating bool `json:"creating,omitempty"`
}

type PackageUsage struct {
	Bots      int `json:"bots"`
	RAMMB     int `json:"ram_mb"`
	CPUMillis int `json:"cpu_millis"`
}

// Package is a bought package with what it holds today.
type Package struct {
	ID    string      `json:"id"`
	User  string      `json:"user"`
	Plan  PackagePlan `json:"plan"`
	State string      `json:"state"` // active, grace, expired, cancelled

	StartedAt  time.Time `json:"started_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	GraceUntil time.Time `json:"grace_until"`
	Cancelled  bool      `json:"cancelled"`
	Renewals   int       `json:"renewals"`

	Used PackageUsage `json:"used"`
	Bots []PackageBot `json:"bots"`

	// Full names the first limit that stops another bot ("", "bots", "ram",
	// "cpu"): what the create flow tells the customer.
	Full string `json:"full,omitempty"`
}

type PackageList struct {
	Items []Package `json:"items"`
	// Orders are the buys and renewals still in flight or recently ended.
	Orders []PackageOrder `json:"orders,omitempty"`
}

// PackageOrder is the money side of buying or renewing a package.
type PackageOrder struct {
	ID        string    `json:"id"`
	User      string    `json:"user"`
	Plan      string    `json:"plan"`
	PlanTitle string    `json:"plan_title"`
	Renewal   bool      `json:"renewal"`
	Free      bool      `json:"free"`
	Price     Money     `json:"price"`
	State     string    `json:"state"` // requested, held, completed, refused, failed
	Package   string    `json:"package,omitempty"`
	Failure   string    `json:"failure,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type PackageBuyRequest struct {
	Caller Caller `json:"caller"`
	User   string `json:"user"`
	Plan   string `json:"plan"`
	Key    string `json:"key"`
}

func (r PackageBuyRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case !strings.HasPrefix(r.User, "user:"):
		return fmt.Errorf("creatorv1: user must be \"user:<telegram id>\"")
	case r.Plan == "" || r.Key == "":
		return fmt.Errorf("creatorv1: plan and key are required")
	}
	return nil
}

// PackageRef names one of the caller's packages (renew, cancel, resume).
type PackageRef struct {
	Caller  Caller `json:"caller"`
	User    string `json:"user"`
	Package string `json:"package"`
	Key     string `json:"key,omitempty"` // required for renew
}

func (r PackageRef) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if !strings.HasPrefix(r.User, "user:") || r.Package == "" {
		return fmt.Errorf("creatorv1: user and package are required")
	}
	return nil
}

// PackageBotRequest creates a bot inside a package: free, with the same token
// rules as a purchase. Product is the product id or slug.
type PackageBotRequest struct {
	Caller  Caller `json:"caller"`
	User    string `json:"user"`
	Package string `json:"package"`
	Product string `json:"product"`

	Title    string          `json:"title"`
	Username string          `json:"username"`
	Settings json.RawMessage `json:"settings"`
	Key      string          `json:"key"`
}

func (r PackageBotRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case !strings.HasPrefix(r.User, "user:"):
		return fmt.Errorf("creatorv1: user must be \"user:<telegram id>\"")
	case r.Package == "" || r.Product == "" || r.Key == "":
		return fmt.Errorf("creatorv1: package, product and key are required")
	case strings.TrimPrefix(strings.TrimSpace(r.Username), "@") == "":
		return fmt.Errorf("creatorv1: the bot username is required")
	case len(r.Title) > 80:
		return fmt.Errorf("creatorv1: title is too long")
	case len(r.Settings) > 16<<10:
		return fmt.Errorf("creatorv1: settings are too large")
	case len(r.Settings) > 0 && !json.Valid(r.Settings):
		return fmt.Errorf("creatorv1: settings are not valid JSON")
	}
	return nil
}

// PackageBotRemoveRequest removes a bot from its package. Username must repeat
// the bot's @username: the confirmation names the bot.
type PackageBotRemoveRequest struct {
	Caller   Caller `json:"caller"`
	User     string `json:"user"`
	Instance string `json:"instance"`
	Username string `json:"username"`
}

type PackageBotRemoved struct {
	Instance string `json:"instance"`
	Removed  bool   `json:"removed"`
}

type AdminPackagePlanCreate struct {
	Caller       Caller   `json:"caller"`
	Key          string   `json:"key"`
	Title        string   `json:"title"`
	Free         bool     `json:"free"`
	PriceMinor   int64    `json:"price_minor"`
	TermDays     int      `json:"term_days"`
	Renewable    bool     `json:"renewable"`
	GraceDays    int      `json:"grace_days"`
	MaxBots      int      `json:"max_bots"`
	RAMMB        int      `json:"ram_mb"`
	CPUMillis    int      `json:"cpu_millis"`
	TrafficBytes int64    `json:"traffic_bytes"`
	Products     []string `json:"products,omitempty"` // product ids; empty = all
	ServerTags   []string `json:"server_tags,omitempty"`
	MaxPerUser   *int     `json:"max_per_user,omitempty"`
}

type AdminUserPackagesRequest struct {
	Caller Caller `json:"caller"`
	User   string `json:"user"`
}
