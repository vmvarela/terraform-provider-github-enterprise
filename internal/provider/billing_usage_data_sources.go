package provider

import (
	"context"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/vmvarela/terraform-provider-github-enterprise/internal/client"
)

var billingUsageTypes_ = map[string]attr.Type{
	"date":              types.StringType,
	"product":           types.StringType,
	"sku":               types.StringType,
	"quantity":          types.Float64Type,
	"unit_type":         types.StringType,
	"price_per_unit":    types.Float64Type,
	"gross_amount":      types.Float64Type,
	"discount_amount":   types.Float64Type,
	"net_amount":        types.Float64Type,
	"organization_name": types.StringType,
	"repository_name":   types.StringType,
}

var billingUsageSummaryTypes_ = map[string]attr.Type{
	"product":           types.StringType,
	"sku":               types.StringType,
	"unit_type":         types.StringType,
	"price_per_unit":    types.Float64Type,
	"gross_quantity":    types.Float64Type,
	"gross_amount":      types.Float64Type,
	"discount_quantity": types.Float64Type,
	"discount_amount":   types.Float64Type,
	"net_quantity":      types.Float64Type,
	"net_amount":        types.Float64Type,
}

func billingUsageItemAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"date":              schema.StringAttribute{Computed: true, MarkdownDescription: "Usage date in `YYYY-MM-DD` format."},
		"product":           schema.StringAttribute{Computed: true, MarkdownDescription: "Product the usage belongs to."},
		"sku":               schema.StringAttribute{Computed: true, MarkdownDescription: "SKU the usage is billed under."},
		"quantity":          schema.Float64Attribute{Computed: true, MarkdownDescription: "Number of units used."},
		"unit_type":         schema.StringAttribute{Computed: true, MarkdownDescription: "Unit the quantity is measured in."},
		"price_per_unit":    schema.Float64Attribute{Computed: true, MarkdownDescription: "Price per unit, in dollars."},
		"gross_amount":      schema.Float64Attribute{Computed: true, MarkdownDescription: "Amount before discounts, in dollars."},
		"discount_amount":   schema.Float64Attribute{Computed: true, MarkdownDescription: "Discount applied, in dollars."},
		"net_amount":        schema.Float64Attribute{Computed: true, MarkdownDescription: "Amount after discounts, in dollars."},
		"organization_name": schema.StringAttribute{Computed: true, MarkdownDescription: "Organization the usage belongs to, or null."},
		"repository_name":   schema.StringAttribute{Computed: true, MarkdownDescription: "Repository the usage belongs to, or null when the usage is not scoped to a repository."},
	}
}

func billingUsageSummaryItemAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"product":           schema.StringAttribute{Computed: true, MarkdownDescription: "Product the usage belongs to."},
		"sku":               schema.StringAttribute{Computed: true, MarkdownDescription: "SKU the usage is billed under."},
		"unit_type":         schema.StringAttribute{Computed: true, MarkdownDescription: "Unit the quantities are measured in."},
		"price_per_unit":    schema.Float64Attribute{Computed: true, MarkdownDescription: "Price per unit, in dollars."},
		"gross_quantity":    schema.Float64Attribute{Computed: true, MarkdownDescription: "Quantity before discounts."},
		"gross_amount":      schema.Float64Attribute{Computed: true, MarkdownDescription: "Amount before discounts, in dollars."},
		"discount_quantity": schema.Float64Attribute{Computed: true, MarkdownDescription: "Quantity deducted as discount."},
		"discount_amount":   schema.Float64Attribute{Computed: true, MarkdownDescription: "Discount applied, in dollars."},
		"net_quantity":      schema.Float64Attribute{Computed: true, MarkdownDescription: "Quantity after discounts."},
		"net_amount":        schema.Float64Attribute{Computed: true, MarkdownDescription: "Amount after discounts, in dollars."},
	}
}

// usageFilter reads an optional filter; an unset attribute stays out of the
// query string and out of the deterministic id.
func usageFilter(v types.String) string {
	if v.IsNull() {
		return ""
	}
	return v.ValueString()
}

// billingUsageID keeps the deterministic identity: enterprise:kind plus every
// set filter in query order, escaped so a value cannot forge separators.
func billingUsageID(enterprise, kind string, filters [][2]string) string {
	id := joinID(enterprise, kind)
	sep := "?"
	for _, f := range filters {
		if f[1] == "" {
			continue
		}
		id += sep + f[0] + "=" + url.QueryEscape(f[1])
		sep = "&"
	}
	return id
}

func billingUsageObject(it client.UsageItem) (types.Object, diag.Diagnostics) {
	return types.ObjectValue(billingUsageTypes_, map[string]attr.Value{
		"date":              types.StringValue(it.Date),
		"product":           types.StringValue(it.Product),
		"sku":               types.StringValue(it.SKU),
		"quantity":          types.Float64Value(it.Quantity),
		"unit_type":         types.StringValue(it.UnitType),
		"price_per_unit":    types.Float64Value(it.PricePerUnit),
		"gross_amount":      types.Float64Value(it.GrossAmount),
		"discount_amount":   types.Float64Value(it.DiscountAmount),
		"net_amount":        types.Float64Value(it.NetAmount),
		"organization_name": nullIfEmpty(it.OrganizationName),
		"repository_name":   nullIfEmpty(it.RepositoryName),
	})
}

func billingUsageSummaryObject(it client.UsageSummaryItem) (types.Object, diag.Diagnostics) {
	return types.ObjectValue(billingUsageSummaryTypes_, map[string]attr.Value{
		"product":           types.StringValue(it.Product),
		"sku":               types.StringValue(it.SKU),
		"unit_type":         types.StringValue(it.UnitType),
		"price_per_unit":    types.Float64Value(it.PricePerUnit),
		"gross_quantity":    types.Float64Value(it.GrossQuantity),
		"gross_amount":      types.Float64Value(it.GrossAmount),
		"discount_quantity": types.Float64Value(it.DiscountQuantity),
		"discount_amount":   types.Float64Value(it.DiscountAmount),
		"net_quantity":      types.Float64Value(it.NetQuantity),
		"net_amount":        types.Float64Value(it.NetAmount),
	})
}

type billingUsageDataSource struct{ configuredDataSource }
type billingUsageDataModel struct {
	ID           types.String `tfsdk:"id"`
	Enterprise   types.String `tfsdk:"enterprise_slug"`
	Year         types.String `tfsdk:"year"`
	Month        types.String `tfsdk:"month"`
	Day          types.String `tfsdk:"day"`
	CostCenterID types.String `tfsdk:"cost_center_id"`
	UsageItems   types.List   `tfsdk:"usage_items"`
}

func (d *billingUsageDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = resourceTypePrefix + "_billing_usage"
}
func (d *billingUsageDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Reads the itemized billing usage report, one row per day, product and SKU. Read-only: it never creates or changes anything. Omitted period filters follow GitHub's defaults; set `year`, `month` and `day` explicitly when the period must stay stable. Without `cost_center_id` GitHub returns only usage not assigned to a cost center. Requires the enhanced billing platform.", Attributes: map[string]schema.Attribute{
		"id":              schema.StringAttribute{Computed: true, MarkdownDescription: "Deterministic query identity: enterprise_slug:billing_usage, plus the escaped filters when set."},
		"enterprise_slug": enterpriseDataAttribute(),
		"year":            schema.StringAttribute{Optional: true, MarkdownDescription: "Calendar year to report on. Omitted means the current year.", Validators: []validator.String{patternRule(`^\d{4}$`, "Use a four-digit year, for example 2026.")}},
		"month":           schema.StringAttribute{Optional: true, MarkdownDescription: "Month to report on, `1` to `12`. Omitted, GitHub applies its default month; set it with `year` for a stable period.", Validators: []validator.String{patternRule(`^(?:[1-9]|1[0-2])$`, "Use a month from 1 to 12, without a leading zero.")}},
		"day":             schema.StringAttribute{Optional: true, MarkdownDescription: "Day of the month to report on, `1` to `31`. Omitted, GitHub applies its default day; set it with `year` and `month` for a stable period.", Validators: []validator.String{patternRule(`^(?:[1-9]|[12][0-9]|3[01])$`, "Use a day from 1 to 31, without a leading zero.")}},
		"cost_center_id":  schema.StringAttribute{Optional: true, MarkdownDescription: "Cost center to report on. Without it GitHub returns only usage not assigned to a cost center.", Validators: []validator.String{nameRule()}},
		"usage_items":     schema.ListNestedAttribute{Computed: true, MarkdownDescription: "Usage rows in API order.", NestedObject: schema.NestedAttributeObject{Attributes: billingUsageItemAttributes()}},
	}}
}
func (d *billingUsageDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data billingUsageDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	enterprise, ok := d.enterpriseSlugOr(data.Enterprise)
	if !ok {
		resp.Diagnostics.AddAttributeError(path.Root("enterprise_slug"), "Missing enterprise slug", missingSlug)
		return
	}
	data.Enterprise = enterprise
	q := client.BillingUsageQuery{
		Year: usageFilter(data.Year), Month: usageFilter(data.Month), Day: usageFilter(data.Day), CostCenterID: usageFilter(data.CostCenterID),
	}
	items, err := d.client.UsageReport(ctx, enterprise.ValueString(), q)
	if err != nil {
		resp.Diagnostics.AddError("Read billing usage", err.Error())
		return
	}
	values := make([]attr.Value, 0, len(items))
	for _, it := range items {
		obj, ds := billingUsageObject(it)
		resp.Diagnostics.Append(ds...)
		values = append(values, obj)
	}
	var ds diag.Diagnostics
	data.UsageItems, ds = types.ListValue(types.ObjectType{AttrTypes: billingUsageTypes_}, values)
	resp.Diagnostics.Append(ds...)
	data.ID = types.StringValue(billingUsageID(enterprise.ValueString(), "billing_usage", [][2]string{
		{"year", q.Year}, {"month", q.Month}, {"day", q.Day}, {"cost_center_id", q.CostCenterID},
	}))
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

type billingUsageSummaryDataSource struct{ configuredDataSource }
type billingUsageSummaryDataModel struct {
	ID           types.String `tfsdk:"id"`
	Enterprise   types.String `tfsdk:"enterprise_slug"`
	Year         types.String `tfsdk:"year"`
	Month        types.String `tfsdk:"month"`
	Day          types.String `tfsdk:"day"`
	Organization types.String `tfsdk:"organization"`
	Repository   types.String `tfsdk:"repository"`
	Product      types.String `tfsdk:"product"`
	SKU          types.String `tfsdk:"sku"`
	CostCenterID types.String `tfsdk:"cost_center_id"`
	PeriodYear   types.Int64  `tfsdk:"period_year"`
	PeriodMonth  types.Int64  `tfsdk:"period_month"`
	PeriodDay    types.Int64  `tfsdk:"period_day"`
	UsageItems   types.List   `tfsdk:"usage_items"`
}

func (d *billingUsageSummaryDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = resourceTypePrefix + "_billing_usage_summary"
}
func (d *billingUsageSummaryDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Reads the billing usage aggregated per SKU. Read-only: it never creates or changes anything. Omitted filters follow GitHub's defaults. Unlike the itemized report it covers all cost centers unless `cost_center_id` is set. Only the past 24 months are available, and amounts accrue while the period runs, so two plans reading at different times can differ.", Attributes: map[string]schema.Attribute{
		"id":              schema.StringAttribute{Computed: true, MarkdownDescription: "Deterministic query identity: enterprise_slug:billing_usage_summary, plus the escaped filters when set."},
		"enterprise_slug": enterpriseDataAttribute(),
		"year":            schema.StringAttribute{Optional: true, MarkdownDescription: "Calendar year to aggregate. Omitted means the current year.", Validators: []validator.String{patternRule(`^\d{4}$`, "Use a four-digit year, for example 2026.")}},
		"month":           schema.StringAttribute{Optional: true, MarkdownDescription: "Month to aggregate, `1` to `12`. Omitted means the current month.", Validators: []validator.String{patternRule(`^(?:[1-9]|1[0-2])$`, "Use a month from 1 to 12, without a leading zero.")}},
		"day":             schema.StringAttribute{Optional: true, MarkdownDescription: "Day of the month to aggregate, `1` to `31`. Omitted, GitHub applies its default day.", Validators: []validator.String{patternRule(`^(?:[1-9]|[12][0-9]|3[01])$`, "Use a day from 1 to 31, without a leading zero.")}},
		"organization":    schema.StringAttribute{Optional: true, MarkdownDescription: "Only aggregate usage for this organization.", Validators: []validator.String{nameRule()}},
		"repository":      schema.StringAttribute{Optional: true, MarkdownDescription: "Only aggregate usage for this repository, in `owner/repository` format.", Validators: []validator.String{nameRule()}},
		"product":         schema.StringAttribute{Optional: true, MarkdownDescription: "Only aggregate this product.", Validators: []validator.String{nameRule()}},
		"sku":             schema.StringAttribute{Optional: true, MarkdownDescription: "Only aggregate this SKU.", Validators: []validator.String{nameRule()}},
		"cost_center_id":  schema.StringAttribute{Optional: true, MarkdownDescription: "Cost center to aggregate. Without it the summary covers all cost centers; `none` targets usage not assigned to any cost center.", Validators: []validator.String{nameRule()}},
		"period_year":     schema.Int64Attribute{Computed: true, MarkdownDescription: "Year the summary covers."},
		"period_month":    schema.Int64Attribute{Computed: true, MarkdownDescription: "Month the summary covers, or null when GitHub omits it."},
		"period_day":      schema.Int64Attribute{Computed: true, MarkdownDescription: "Day the summary covers, or null when GitHub omits it."},
		"usage_items":     schema.ListNestedAttribute{Computed: true, MarkdownDescription: "Aggregated usage per SKU in API order.", NestedObject: schema.NestedAttributeObject{Attributes: billingUsageSummaryItemAttributes()}},
	}}
}
func (d *billingUsageSummaryDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data billingUsageSummaryDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	enterprise, ok := d.enterpriseSlugOr(data.Enterprise)
	if !ok {
		resp.Diagnostics.AddAttributeError(path.Root("enterprise_slug"), "Missing enterprise slug", missingSlug)
		return
	}
	data.Enterprise = enterprise
	q := client.BillingUsageSummaryQuery{
		Year: usageFilter(data.Year), Month: usageFilter(data.Month), Day: usageFilter(data.Day),
		Organization: usageFilter(data.Organization), Repository: usageFilter(data.Repository),
		Product: usageFilter(data.Product), SKU: usageFilter(data.SKU), CostCenterID: usageFilter(data.CostCenterID),
	}
	sum, err := d.client.UsageSummary(ctx, enterprise.ValueString(), q)
	if err != nil {
		resp.Diagnostics.AddError("Read billing usage summary", err.Error())
		return
	}
	values := make([]attr.Value, 0, len(sum.Items))
	for _, it := range sum.Items {
		obj, ds := billingUsageSummaryObject(it)
		resp.Diagnostics.Append(ds...)
		values = append(values, obj)
	}
	var ds diag.Diagnostics
	data.UsageItems, ds = types.ListValue(types.ObjectType{AttrTypes: billingUsageSummaryTypes_}, values)
	resp.Diagnostics.Append(ds...)
	data.PeriodYear = types.Int64Value(sum.Period.Year)
	data.PeriodMonth = types.Int64PointerValue(sum.Period.Month)
	data.PeriodDay = types.Int64PointerValue(sum.Period.Day)
	data.ID = types.StringValue(billingUsageID(enterprise.ValueString(), "billing_usage_summary", [][2]string{
		{"year", q.Year}, {"month", q.Month}, {"day", q.Day}, {"organization", q.Organization},
		{"repository", q.Repository}, {"product", q.Product}, {"sku", q.SKU}, {"cost_center_id", q.CostCenterID},
	}))
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
