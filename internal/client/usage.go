package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// BillingUsageQuery filters the itemized usage report. Empty fields are left
// out of the query string.
type BillingUsageQuery struct {
	Year, Month, Day, CostCenterID string
}

// UsageItem is one row of the itemized usage report. Quantity is float64 so a
// fractional value cannot fail the whole read. RepositoryName stays empty for
// rows that are not scoped to a repository.
type UsageItem struct {
	Date, Product, SKU                                   string
	Quantity                                             float64
	UnitType                                             string
	PricePerUnit, GrossAmount, DiscountAmount, NetAmount float64
	OrganizationName, RepositoryName                     string
}

// BillingUsageSummaryQuery filters the aggregated usage report. Empty fields
// are left out of the query string.
type BillingUsageSummaryQuery struct {
	Year, Month, Day                                     string
	Organization, Repository, Product, SKU, CostCenterID string
}

// UsageSummaryPeriod is the period the summary covers. Month and Day are nil
// when the response omits or nulls them.
type UsageSummaryPeriod struct {
	Year  int64
	Month *int64
	Day   *int64
}

type UsageSummaryItem struct {
	Product, SKU, UnitType                                                               string
	PricePerUnit                                                                         float64
	GrossQuantity, GrossAmount, DiscountQuantity, DiscountAmount, NetQuantity, NetAmount float64
}

type UsageSummary struct {
	Period UsageSummaryPeriod
	Items  []UsageSummaryItem
}

type usageItemJSON struct {
	Date             string  `json:"date,omitempty"`
	Product          string  `json:"product,omitempty"`
	SKU              string  `json:"sku,omitempty"`
	Quantity         float64 `json:"quantity,omitempty"`
	UnitType         string  `json:"unitType,omitempty"`
	PricePerUnit     float64 `json:"pricePerUnit,omitempty"`
	GrossAmount      float64 `json:"grossAmount,omitempty"`
	DiscountAmount   float64 `json:"discountAmount,omitempty"`
	NetAmount        float64 `json:"netAmount,omitempty"`
	OrganizationName string  `json:"organizationName,omitempty"`
	RepositoryName   string  `json:"repositoryName,omitempty"`
}

func (it usageItemJSON) item() UsageItem {
	return UsageItem{
		Date:             it.Date,
		Product:          it.Product,
		SKU:              it.SKU,
		Quantity:         it.Quantity,
		UnitType:         it.UnitType,
		PricePerUnit:     it.PricePerUnit,
		GrossAmount:      it.GrossAmount,
		DiscountAmount:   it.DiscountAmount,
		NetAmount:        it.NetAmount,
		OrganizationName: it.OrganizationName,
		RepositoryName:   it.RepositoryName,
	}
}

type usageSummaryItemJSON struct {
	Product          string  `json:"product,omitempty"`
	SKU              string  `json:"sku,omitempty"`
	UnitType         string  `json:"unitType,omitempty"`
	PricePerUnit     float64 `json:"pricePerUnit,omitempty"`
	GrossQuantity    float64 `json:"grossQuantity,omitempty"`
	GrossAmount      float64 `json:"grossAmount,omitempty"`
	DiscountQuantity float64 `json:"discountQuantity,omitempty"`
	DiscountAmount   float64 `json:"discountAmount,omitempty"`
	NetQuantity      float64 `json:"netQuantity,omitempty"`
	NetAmount        float64 `json:"netAmount,omitempty"`
}

func (it usageSummaryItemJSON) item() UsageSummaryItem {
	return UsageSummaryItem{
		Product:          it.Product,
		SKU:              it.SKU,
		UnitType:         it.UnitType,
		PricePerUnit:     it.PricePerUnit,
		GrossQuantity:    it.GrossQuantity,
		GrossAmount:      it.GrossAmount,
		DiscountQuantity: it.DiscountQuantity,
		DiscountAmount:   it.DiscountAmount,
		NetQuantity:      it.NetQuantity,
		NetAmount:        it.NetAmount,
	}
}

type usagePeriodJSON struct {
	Year  int64  `json:"year,omitempty"`
	Month *int64 `json:"month,omitempty"`
	Day   *int64 `json:"day,omitempty"`
}

type usageSummaryJSON struct {
	TimePeriod *usagePeriodJSON       `json:"timePeriod,omitempty"`
	UsageItems []usageSummaryItemJSON `json:"usageItems,omitempty"`
}

// UsageReport returns the itemized usage rows. The array is documented as
// optional, so an absent or null usageItems is an empty result, not an error.
func (c *Client) UsageReport(ctx context.Context, enterprise string, q BillingUsageQuery) ([]UsageItem, error) {
	path := "enterprises/" + seg(enterprise) + "/settings/billing/usage"
	query := url.Values{}
	if q.Year != "" {
		query.Set("year", q.Year)
	}
	if q.Month != "" {
		query.Set("month", q.Month)
	}
	if q.Day != "" {
		query.Set("day", q.Day)
	}
	if q.CostCenterID != "" {
		query.Set("cost_center_id", q.CostCenterID)
	}
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	var out struct {
		UsageItems []usageItemJSON `json:"usageItems"`
	}
	if _, err := c.request(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	items := make([]UsageItem, 0, len(out.UsageItems))
	for _, it := range out.UsageItems {
		items = append(items, it.item())
	}
	return items, nil
}

// UsageSummary returns the aggregated usage for one period. timePeriod is
// documented as required, so its absence is a malformed response.
func (c *Client) UsageSummary(ctx context.Context, enterprise string, q BillingUsageSummaryQuery) (*UsageSummary, error) {
	path := "enterprises/" + seg(enterprise) + "/settings/billing/usage/summary"
	query := url.Values{}
	if q.Year != "" {
		query.Set("year", q.Year)
	}
	if q.Month != "" {
		query.Set("month", q.Month)
	}
	if q.Day != "" {
		query.Set("day", q.Day)
	}
	if q.Organization != "" {
		query.Set("organization", q.Organization)
	}
	if q.Repository != "" {
		query.Set("repository", q.Repository)
	}
	if q.Product != "" {
		query.Set("product", q.Product)
	}
	if q.SKU != "" {
		query.Set("sku", q.SKU)
	}
	if q.CostCenterID != "" {
		query.Set("cost_center_id", q.CostCenterID)
	}
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	var out usageSummaryJSON
	if _, err := c.request(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	if out.TimePeriod == nil {
		return nil, fmt.Errorf("GitHub returned a usage summary without timePeriod")
	}
	items := make([]UsageSummaryItem, 0, len(out.UsageItems))
	for _, it := range out.UsageItems {
		items = append(items, it.item())
	}
	return &UsageSummary{
		Period: UsageSummaryPeriod{Year: out.TimePeriod.Year, Month: out.TimePeriod.Month, Day: out.TimePeriod.Day},
		Items:  items,
	}, nil
}
