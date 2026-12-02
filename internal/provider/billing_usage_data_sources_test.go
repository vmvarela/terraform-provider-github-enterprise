package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func firstUsageItem(t *testing.T, list types.List) map[string]attr.Value {
	t.Helper()
	if list.IsNull() {
		t.Fatal("usage_items is null")
	}
	elems := list.Elements()
	if len(elems) != 1 {
		t.Fatalf("usage_items has %d elements", len(elems))
	}
	return elems[0].(types.Object).Attributes()
}

func TestBillingUsageDataSourceReadsRow(t *testing.T) {
	var path, query string
	c := budgetTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		query = r.URL.RawQuery
		fmt.Fprint(w, `{"usageItems":[{"date":"2026-11-01","product":"actions","sku":"minutes","quantity":120.5,"unitType":"minutes","pricePerUnit":0.008,"grossAmount":0.96,"discountAmount":0.1,"netAmount":0.86,"organizationName":"octo-org","repositoryName":null}]}`)
	})
	d := &billingUsageDataSource{configuredDataSource{client: c}}
	state, resp := readBudgetDataSource(t, d, billingUsageDataModel{
		Enterprise: types.StringValue("acme"),
		Year:       types.StringValue("2026"), Month: types.StringValue("11"), Day: types.StringValue("01"),
		CostCenterID: types.StringValue("cc 1&2"),
		ID:           types.StringNull(), UsageItems: types.ListNull(types.ObjectType{AttrTypes: billingUsageTypes_}),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if path != "/enterprises/acme/settings/billing/usage" {
		t.Errorf("path = %s", path)
	}
	for _, want := range []string{"year=2026", "month=11", "day=01", "cost_center_id=cc+1%262"} {
		if !strings.Contains(query, want) {
			t.Errorf("query %q missing %q", query, want)
		}
	}
	var got billingUsageDataModel
	state.Get(context.Background(), &got)
	wantID := "acme:billing_usage?year=2026&month=11&day=01&cost_center_id=" + url.QueryEscape("cc 1&2")
	if got.ID.ValueString() != wantID {
		t.Errorf("id = %s, want %s", got.ID.ValueString(), wantID)
	}
	a := firstUsageItem(t, got.UsageItems)
	if q := a["quantity"].(types.Float64); q.ValueFloat64() != 120.5 {
		t.Errorf("quantity = %v", q)
	}
	for _, k := range []string{"price_per_unit", "gross_amount", "discount_amount", "net_amount"} {
		if a[k].(types.Float64).IsNull() {
			t.Errorf("%s is null", k)
		}
	}
	if v := a["price_per_unit"].(types.Float64).ValueFloat64(); v != 0.008 {
		t.Errorf("price_per_unit = %v", v)
	}
	if v := a["net_amount"].(types.Float64).ValueFloat64(); v != 0.86 {
		t.Errorf("net_amount = %v", v)
	}
	if rn := a["repository_name"].(types.String); !rn.IsNull() {
		t.Errorf("repository_name = %v, want null", rn)
	}
	if v := a["organization_name"].(types.String).ValueString(); v != "octo-org" {
		t.Errorf("organization_name = %q", v)
	}
}

func TestBillingUsageDataSourceEmptyIsNotNull(t *testing.T) {
	for _, body := range []string{`{"usageItems":[]}`, `{}`} {
		var query string
		c := budgetTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			query = r.URL.RawQuery
			fmt.Fprint(w, body)
		})
		d := &billingUsageDataSource{configuredDataSource{client: c}}
		state, resp := readBudgetDataSource(t, d, billingUsageDataModel{
			Enterprise: types.StringValue("acme"),
			Year:       types.StringNull(), Month: types.StringNull(), Day: types.StringNull(), CostCenterID: types.StringNull(),
			ID: types.StringNull(), UsageItems: types.ListNull(types.ObjectType{AttrTypes: billingUsageTypes_}),
		})
		if resp.Diagnostics.HasError() {
			t.Fatalf("%s: %v", body, resp.Diagnostics)
		}
		var got billingUsageDataModel
		state.Get(context.Background(), &got)
		if got.UsageItems.IsNull() || got.UsageItems.String() != "[]" {
			t.Errorf("%s: usage_items = %v, want []", body, got.UsageItems)
		}
		if query != "" {
			t.Errorf("%s: omitted filters must not be sent, query %q", body, query)
		}
		if got.ID.ValueString() != "acme:billing_usage" {
			t.Errorf("%s: id = %s", body, got.ID.ValueString())
		}
	}
}

func TestBillingUsageSummaryDataSourceReadsPeriodAndItems(t *testing.T) {
	var path, query string
	c := budgetTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		query = r.URL.RawQuery
		fmt.Fprint(w, `{"timePeriod":{"year":2026,"month":11},"usageItems":[{"product":"actions","sku":"minutes","unitType":"minutes","pricePerUnit":0.008,"grossQuantity":120.5,"grossAmount":0.96,"discountQuantity":10.5,"discountAmount":0.08,"netQuantity":110,"netAmount":0.88}]}`)
	})
	d := &billingUsageSummaryDataSource{configuredDataSource{client: c}}
	state, resp := readBudgetDataSource(t, d, billingUsageSummaryDataModel{
		Enterprise: types.StringValue("acme"),
		Year:       types.StringValue("2026"), Month: types.StringValue("11"), Day: types.StringValue("01"),
		Organization: types.StringValue("octo-org"), Repository: types.StringValue("octo-repo"),
		Product: types.StringValue("actions"), SKU: types.StringValue("minutes"), CostCenterID: types.StringValue("cc-1"),
		ID: types.StringNull(), PeriodYear: types.Int64Null(), PeriodMonth: types.Int64Null(), PeriodDay: types.Int64Null(),
		UsageItems: types.ListNull(types.ObjectType{AttrTypes: billingUsageSummaryTypes_}),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if path != "/enterprises/acme/settings/billing/usage/summary" {
		t.Errorf("path = %s", path)
	}
	for _, want := range []string{
		"year=2026", "month=11", "day=01", "organization=octo-org",
		"repository=octo-repo", "product=actions", "sku=minutes", "cost_center_id=cc-1",
	} {
		if !strings.Contains(query, want) {
			t.Errorf("query %q missing %q", query, want)
		}
	}
	var got billingUsageSummaryDataModel
	state.Get(context.Background(), &got)
	wantID := "acme:billing_usage_summary?year=2026&month=11&day=01&organization=octo-org&repository=octo-repo&product=actions&sku=minutes&cost_center_id=cc-1"
	if got.ID.ValueString() != wantID {
		t.Errorf("id = %s, want %s", got.ID.ValueString(), wantID)
	}
	if got.PeriodYear.ValueInt64() != 2026 || got.PeriodMonth.ValueInt64() != 11 {
		t.Errorf("period = %d-%d, want 2026-11", got.PeriodYear.ValueInt64(), got.PeriodMonth.ValueInt64())
	}
	// The API omitted day: it must stay null, never 0.
	if !got.PeriodDay.IsNull() {
		t.Errorf("period_day = %v, want null", got.PeriodDay)
	}
	a := firstUsageItem(t, got.UsageItems)
	for _, k := range []string{"gross_quantity", "gross_amount", "discount_quantity", "discount_amount", "net_quantity", "net_amount"} {
		if a[k].(types.Float64).IsNull() {
			t.Errorf("%s is null", k)
		}
	}
	if v := a["gross_quantity"].(types.Float64).ValueFloat64(); v != 120.5 {
		t.Errorf("gross_quantity = %v", v)
	}
	if v := a["discount_quantity"].(types.Float64).ValueFloat64(); v != 10.5 {
		t.Errorf("discount_quantity = %v", v)
	}
	if v := a["net_quantity"].(types.Float64).ValueFloat64(); v != 110 {
		t.Errorf("net_quantity = %v", v)
	}
	if v := a["net_amount"].(types.Float64).ValueFloat64(); v != 0.88 {
		t.Errorf("net_amount = %v", v)
	}
	if v := a["sku"].(types.String).ValueString(); v != "minutes" {
		t.Errorf("sku = %q", v)
	}

	// A period without month or day reports both as null.
	c2 := budgetTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"timePeriod":{"year":2026}}`)
	})
	d2 := &billingUsageSummaryDataSource{configuredDataSource{client: c2}}
	state2, resp2 := readBudgetDataSource(t, d2, billingUsageSummaryDataModel{
		Enterprise: types.StringValue("acme"), Year: types.StringValue("2026"),
		Month: types.StringNull(), Day: types.StringNull(),
		Organization: types.StringNull(), Repository: types.StringNull(), Product: types.StringNull(), SKU: types.StringNull(), CostCenterID: types.StringNull(),
		ID: types.StringNull(), PeriodYear: types.Int64Null(), PeriodMonth: types.Int64Null(), PeriodDay: types.Int64Null(),
		UsageItems: types.ListNull(types.ObjectType{AttrTypes: billingUsageSummaryTypes_}),
	})
	if resp2.Diagnostics.HasError() {
		t.Fatal(resp2.Diagnostics)
	}
	var got2 billingUsageSummaryDataModel
	state2.Get(context.Background(), &got2)
	if !got2.PeriodMonth.IsNull() || !got2.PeriodDay.IsNull() {
		t.Errorf("period month/day = %v/%v, want both null", got2.PeriodMonth, got2.PeriodDay)
	}
}

func TestBillingUsageSummaryDataSourceEmptyIsNotNull(t *testing.T) {
	var query string
	c := budgetTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		fmt.Fprint(w, `{"timePeriod":{"year":2026},"usageItems":[]}`)
	})
	d := &billingUsageSummaryDataSource{configuredDataSource{client: c}}
	state, resp := readBudgetDataSource(t, d, billingUsageSummaryDataModel{
		Enterprise: types.StringValue("acme"),
		Year:       types.StringNull(), Month: types.StringNull(), Day: types.StringNull(),
		Organization: types.StringNull(), Repository: types.StringNull(), Product: types.StringNull(), SKU: types.StringNull(), CostCenterID: types.StringNull(),
		ID: types.StringNull(), PeriodYear: types.Int64Null(), PeriodMonth: types.Int64Null(), PeriodDay: types.Int64Null(),
		UsageItems: types.ListNull(types.ObjectType{AttrTypes: billingUsageSummaryTypes_}),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var got billingUsageSummaryDataModel
	state.Get(context.Background(), &got)
	if got.UsageItems.IsNull() || got.UsageItems.String() != "[]" {
		t.Errorf("usage_items = %v, want []", got.UsageItems)
	}
	if query != "" {
		t.Errorf("omitted filters must not be sent, query %q", query)
	}
	if got.ID.ValueString() != "acme:billing_usage_summary" {
		t.Errorf("id = %s", got.ID.ValueString())
	}
}
