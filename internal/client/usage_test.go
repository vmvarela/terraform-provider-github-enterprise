package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// usageClient serves without the /api prefix the shared helper adds, so tests
// can assert the exact documented paths.
func usageClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	c, err := New(s.URL, "mock-token", DefaultAPIVersion)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestUsageReportPathQueryAndFields(t *testing.T) {
	var rawQuery string
	c := usageClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/enterprises/acme/settings/billing/usage" {
			t.Errorf("path %q", r.URL.EscapedPath())
		}
		rawQuery = r.URL.RawQuery
		fmt.Fprint(w, `{"usageItems":[{"date":"2026-11-01","product":"actions","sku":"minutes","quantity":120.5,"unitType":"minutes","pricePerUnit":0.008,"grossAmount":0.96,"discountAmount":0.1,"netAmount":0.86,"organizationName":"octo-org","repositoryName":null}]}`)
	})
	items, err := c.UsageReport(context.Background(), "acme", BillingUsageQuery{Year: "2026", Month: "11", Day: "01", CostCenterID: "cc-1"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "cost_center_id=cc-1&day=01&month=11&year=2026"; rawQuery != want {
		t.Errorf("query %q, want %q", rawQuery, want)
	}
	if len(items) != 1 {
		t.Fatalf("items %+v", items)
	}
	it := items[0]
	if it.Quantity != 120.5 || it.PricePerUnit != 0.008 || it.GrossAmount != 0.96 || it.DiscountAmount != 0.1 || it.NetAmount != 0.86 || it.OrganizationName != "octo-org" {
		t.Errorf("decoded %+v", it)
	}
	if it.RepositoryName != "" {
		t.Errorf("null repositoryName = %q, want empty", it.RepositoryName)
	}
}

func TestUsageReportOmitsUnsetFilters(t *testing.T) {
	var rawQuery string
	c := usageClient(t, func(w http.ResponseWriter, r *http.Request) {
		rawQuery = r.URL.RawQuery
		fmt.Fprint(w, `{"usageItems":[]}`)
	})
	if _, err := c.UsageReport(context.Background(), "acme", BillingUsageQuery{Year: "2026"}); err != nil {
		t.Fatal(err)
	}
	if want := "year=2026"; rawQuery != want {
		t.Errorf("query %q, want %q", rawQuery, want)
	}
}

func TestUsageReportAbsentItemsAreEmpty(t *testing.T) {
	for _, body := range []string{`{"usageItems":[]}`, `{}`} {
		c := usageClient(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
		items, err := c.UsageReport(context.Background(), "acme", BillingUsageQuery{})
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if items == nil || len(items) != 0 {
			t.Errorf("%s: got %+v, want empty non-nil slice", body, items)
		}
	}
}

func TestUsageSummaryPathQueryAndPeriod(t *testing.T) {
	var rawQuery string
	c := usageClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/enterprises/acme/settings/billing/usage/summary" {
			t.Errorf("path %q", r.URL.EscapedPath())
		}
		rawQuery = r.URL.RawQuery
		fmt.Fprint(w, `{"timePeriod":{"year":2026},"usageItems":[{"product":"actions","sku":"minutes","unitType":"minutes","pricePerUnit":0.008,"grossQuantity":120.5,"grossAmount":0.96,"discountQuantity":10.5,"discountAmount":0.08,"netQuantity":110,"netAmount":0.88}]}`)
	})
	q := BillingUsageSummaryQuery{Year: "2026", Month: "11", Day: "01", Organization: "octo-org", Repository: "octo-repo", Product: "actions", SKU: "minutes", CostCenterID: "cc-1"}
	sum, err := c.UsageSummary(context.Background(), "acme", q)
	if err != nil {
		t.Fatal(err)
	}
	want := "cost_center_id=cc-1&day=01&month=11&organization=octo-org&product=actions&repository=octo-repo&sku=minutes&year=2026"
	if rawQuery != want {
		t.Errorf("query %q, want %q", rawQuery, want)
	}
	if sum.Period.Year != 2026 || sum.Period.Month != nil || sum.Period.Day != nil {
		t.Errorf("period %+v", sum.Period)
	}
	if len(sum.Items) != 1 {
		t.Fatalf("items %+v", sum.Items)
	}
	it := sum.Items[0]
	if it.Product != "actions" || it.SKU != "minutes" || it.GrossQuantity != 120.5 || it.DiscountQuantity != 10.5 || it.NetQuantity != 110 || it.NetAmount != 0.88 {
		t.Errorf("decoded %+v", it)
	}
}

func TestUsageSummaryAbsentItemsAreEmpty(t *testing.T) {
	c := usageClient(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"timePeriod":{"year":2026},"usageItems":[]}`)
	})
	sum, err := c.UsageSummary(context.Background(), "acme", BillingUsageSummaryQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if sum == nil {
		t.Fatal("nil summary")
	}
	if sum.Items == nil || len(sum.Items) != 0 {
		t.Errorf("got %+v, want empty non-nil slice", sum.Items)
	}
}

func TestUsageSummaryRejectsMissingTimePeriod(t *testing.T) {
	c := usageClient(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{}`) })
	if _, err := c.UsageSummary(context.Background(), "acme", BillingUsageSummaryQuery{}); err == nil {
		t.Fatal("accepted a summary without timePeriod")
	}
}
