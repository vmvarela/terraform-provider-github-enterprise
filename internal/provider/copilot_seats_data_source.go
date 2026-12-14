package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/vmvarela/terraform-provider-github-enterprise/internal/client"
)

var copilotSeatTypes = map[string]attr.Type{
	"user_id": types.Int64Type, "login": types.StringType, "organization": types.StringType,
	"plan_type": types.StringType, "created_at": types.StringType, "pending_cancellation_date": types.StringType,
}

type copilotSeatsDataSource struct{ configuredDataSource }
type copilotSeatsDataModel struct {
	ID           types.String `tfsdk:"id"`
	Enterprise   types.String `tfsdk:"enterprise_slug"`
	Organization types.String `tfsdk:"organization"`
	TotalSeats   types.Int64  `tfsdk:"total_seats"`
	Seats        types.List   `tfsdk:"seats"`
}

func (d *copilotSeatsDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = resourceTypePrefix + "_copilot_seats"
}

func (d *copilotSeatsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Lists Copilot seat assignment records for one organization in an enterprise. This read-only data source follows every enterprise API page and sorts matching records by user_id. Enterprise team assignments with a null organization are excluded. GitHub reports total_seats as unique billable seats across the enterprise; this data source's total_seats is the number of matching organization assignment records. This public-preview endpoint can change. Fine-grained tokens require either Enterprise Copilot license management (read) or Enterprise administration (read); classic personal access tokens require manage_billing:copilot or read:enterprise. Only enterprise owners and billing managers can view seats across child organizations and enterprise teams.",
		Attributes: map[string]schema.Attribute{
			"id":              schema.StringAttribute{Computed: true, MarkdownDescription: "enterprise_slug:organization:copilot_seats."},
			"enterprise_slug": enterpriseDataAttribute(),
			"organization":    schema.StringAttribute{Required: true, MarkdownDescription: "Organization login to select from the enterprise seat assignment records.", Validators: []validator.String{organizationLoginRule()}},
			"total_seats":     schema.Int64Attribute{Computed: true, MarkdownDescription: "Number of returned seat assignment records for this organization; this can differ from GitHub's enterprise-wide unique billable seat total."},
			"seats": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "Organization seat assignment records sorted by user_id.", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"user_id":                   schema.Int64Attribute{Computed: true, MarkdownDescription: "Stable GitHub user ID."},
				"login":                     schema.StringAttribute{Computed: true, MarkdownDescription: "Current GitHub username; it can change."},
				"organization":              schema.StringAttribute{Computed: true, MarkdownDescription: "Organization login associated with this seat assignment."},
				"plan_type":                 schema.StringAttribute{Computed: true, MarkdownDescription: "Copilot plan type, or null when GitHub omits it."},
				"created_at":                schema.StringAttribute{Computed: true, MarkdownDescription: "Seat assignment creation timestamp."},
				"pending_cancellation_date": schema.StringAttribute{Computed: true, MarkdownDescription: "Scheduled cancellation date, or null when not pending cancellation."},
			}}},
		},
	}
}

func (d *copilotSeatsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data copilotSeatsDataModel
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
	seats, _, err := d.client.CopilotEnterpriseSeats(ctx, enterprise.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("List Copilot enterprise seats", err.Error())
		return
	}
	matching := make([]*client.CopilotEnterpriseSeat, 0)
	seen := make(map[int64]struct{})
	for _, seat := range seats {
		if seat.Organization == nil || !strings.EqualFold(*seat.Organization, data.Organization.ValueString()) {
			continue
		}
		if !seat.AssigneePresent || seat.UserID <= 0 || strings.TrimSpace(seat.Login) == "" || seat.CreatedAt == "" {
			resp.Diagnostics.AddError("Incomplete Copilot seat assignment", fmt.Sprintf("GitHub returned an incomplete Copilot seat assignment for organization %q.", data.Organization.ValueString()))
			return
		}
		if _, exists := seen[seat.UserID]; exists {
			resp.Diagnostics.AddError("Duplicate Copilot seat assignment", fmt.Sprintf("GitHub returned more than one Copilot seat assignment for user_id %d in organization %q.", seat.UserID, data.Organization.ValueString()))
			return
		}
		seen[seat.UserID] = struct{}{}
		matching = append(matching, seat)
	}
	sort.Slice(matching, func(i, j int) bool { return matching[i].UserID < matching[j].UserID })
	values := make([]attr.Value, 0, len(matching))
	for _, seat := range matching {
		value, diags := types.ObjectValue(copilotSeatTypes, map[string]attr.Value{
			"user_id": types.Int64Value(seat.UserID), "login": types.StringValue(seat.Login),
			"organization": types.StringValue(*seat.Organization), "plan_type": types.StringPointerValue(seat.PlanType),
			"created_at": types.StringValue(seat.CreatedAt), "pending_cancellation_date": types.StringPointerValue(seat.PendingCancellationDate),
		})
		resp.Diagnostics.Append(diags...)
		values = append(values, value)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	list, diags := types.ListValue(types.ObjectType{AttrTypes: copilotSeatTypes}, values)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.Seats = list
	data.TotalSeats = types.Int64Value(int64(len(matching)))
	data.ID = types.StringValue(joinID(enterprise.ValueString(), data.Organization.ValueString(), "copilot_seats"))
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
