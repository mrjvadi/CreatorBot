package creatorv1

import "fmt"

// Operator reports: trends over a window of 7, 30 or 90 days, all computed in
// creator's database.
//
//	svc.v1.creator.admin.reports   ReportsRequest → Reports
//
// Days are Asia/Tehran calendar days, oldest first, zero-filled. A purchase or
// package order is dated by when it was requested (created_at), the same
// clock as Stats.PurchasesToday. Revenue counts only COMPLETED paid purchases
// and package orders: never holds, refusals, failures or free plans; a bot
// created inside a package is a free hidden purchase and is not counted at
// all (the package order is). Revenue is summed in RevenueAsset only; paid
// completions in any other asset are counted in OtherAssetPurchases and left
// out of RevenueMinor. Nothing here names a user, a token or a secret.
const SubjAdminReports = "svc.v1.creator.admin.reports"

// ReportsRevenueAsset is the asset RevenueMinor is summed in.
const ReportsRevenueAsset = "TON"

// ReportDaysAllowed are the only window lengths creator answers.
var ReportDaysAllowed = []int{7, 30, 90}

// ReportsRequest asks for the report of the last Days days, today included.
type ReportsRequest struct {
	Caller Caller `json:"caller"`
	Days   int    `json:"days"`
}

// Validate checks the caller and that Days is one of ReportDaysAllowed.
func (r ReportsRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	for _, d := range ReportDaysAllowed {
		if r.Days == d {
			return nil
		}
	}
	return fmt.Errorf("days must be one of %v, got %d", ReportDaysAllowed, r.Days)
}

// ReportCounts are the figures of one day or one whole window.
type ReportCounts struct {
	// Purchases and Renewals count completed purchases and package orders,
	// free ones included; PaidPurchases is the paid part of both together.
	Purchases     int `json:"purchases"`
	Renewals      int `json:"renewals"`
	PaidPurchases int `json:"paid_purchases"`
	// RevenueMinor is in minor units of ReportsRevenueAsset.
	RevenueMinor int64 `json:"revenue_minor"`
	// OtherAssetPurchases are paid completions in an asset other than
	// ReportsRevenueAsset; they are not in RevenueMinor.
	OtherAssetPurchases int `json:"other_asset_purchases"`
	// NewUsers are Telegram users whose first activity of any kind fell here.
	NewUsers int `json:"new_users"`
	// NewBots are instances created here (package bots included).
	NewBots int `json:"new_bots"`
	// Ended are bots whose term, grace included, ran out for good here (a
	// renewal moves the end forward, so a renewed bot is not counted).
	Ended int `json:"ended"`
}

// ReportDay is one Tehran calendar day.
type ReportDay struct {
	Day string `json:"day"` // YYYY-MM-DD
	ReportCounts
}

// ReportProduct is one product's sales in the window and its bots running now.
type ReportProduct struct {
	Product      string `json:"product"`
	Title        string `json:"title"`
	Purchases    int    `json:"purchases"`
	RevenueMinor int64  `json:"revenue_minor"`
	Running      int    `json:"running"`
}

// ReportPlan is one plan's or package plan's sales in the window.
type ReportPlan struct {
	Kind         string `json:"kind"` // "plan" or "package"
	Plan         string `json:"plan"`
	Title        string `json:"title"`
	Product      string `json:"product,omitempty"` // "" for a package
	Purchases    int    `json:"purchases"`
	RevenueMinor int64  `json:"revenue_minor"`
}

// Reports answers SubjAdminReports.
type Reports struct {
	Days          int             `json:"days"`
	From          string          `json:"from"` // first Tehran day of the window
	To            string          `json:"to"`   // last (today)
	PreviousFrom  string          `json:"previous_from"`
	PreviousTo    string          `json:"previous_to"`
	RevenueAsset  string          `json:"revenue_asset"`
	Daily         []ReportDay     `json:"daily"`
	Totals        ReportCounts    `json:"totals"`
	Previous      ReportCounts    `json:"previous"`
	ByProduct     []ReportProduct `json:"by_product"`
	ByPlan        []ReportPlan    `json:"by_plan"`
	ActiveBotsNow int             `json:"active_bots_now"`
	// PayingCustomers are distinct Telegram users with a live paid plan
	// subscription or paid package.
	PayingCustomers int `json:"paying_customers"`
}
