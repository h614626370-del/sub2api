package domain

// SubscriptionPackageSnapshot is captured when an order is created and remains
// authoritative after the product or group configuration changes.
type SubscriptionPackageSnapshot struct {
	PlanID        int64    `json:"plan_id"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	GroupName     string   `json:"group_name"`
	Price         float64  `json:"price"`
	Currency      string   `json:"currency"`
	ValidityDays  int      `json:"validity_days"`
	TotalQuotaUSD *float64 `json:"total_quota_usd"`
}
