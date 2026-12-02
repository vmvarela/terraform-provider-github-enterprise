package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/go-github/v93/github"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/vmvarela/terraform-provider-github-enterprise/internal/client"
)

var (
	_ resource.ResourceWithImportState = &costCenterUsersResource{}
	_ resource.ResourceWithModifyPlan  = &costCenterUsersResource{}
)

// costCenterUsersResource is authoritative over the User category of one cost
// center only. It never reads, writes or removes Org, Repo or Team assignments.
type costCenterUsersResource struct{ configuredResource }
type costCenterUsersModel struct {
	ID           types.String `tfsdk:"id"`
	Enterprise   types.String `tfsdk:"enterprise_slug"`
	CostCenterID types.String `tfsdk:"cost_center_id"`
	Users        types.Set    `tfsdk:"users"`
}

// usersOf collects the User assignments only. Every other type (Org, Repo,
// Team and anything unknown) is ignored because this resource does not manage
// it; a blank name still fails closed, in the style of assignmentsOf, because
// a name that cannot be read cannot be removed safely.
func usersOf(cc *github.CostCenter) ([]string, error) {
	var users []string
	for _, res := range cc.Resources {
		if strings.TrimSpace(res.Name) == "" {
			return nil, fmt.Errorf("cost center %s contains a resource without a name; refusing to manage it", cc.ID)
		}
		if res.Type == "User" && !containsExact(users, res.Name) {
			users = append(users, res.Name)
		}
	}
	return users, nil
}

func (m *costCenterUsersModel) desired(ctx context.Context) (a client.CostCenterAssignments, ds diag.Diagnostics) {
	ds = m.Users.ElementsAs(ctx, &a.Users, false)
	return
}
func (m *costCenterUsersModel) setObserved(ctx context.Context, users []string) (ds diag.Diagnostics) {
	v, d := types.SetValueFrom(ctx, types.StringType, append([]string{}, users...))
	ds.Append(d...)
	m.Users = v
	return
}

func (r *costCenterUsersResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = resourceTypePrefix + "_cost_center_users"
}
func (r *costCenterUsersResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Authoritative over the **user assignments of one cost center only**. Organizations, repositories and enterprise teams of that cost center are never read, written or removed by this resource, and out-of-band changes to them never enter its state. Creation refuses a cost center that already has user assignments: import them first (`terraform import ... enterprise_slug:cost_center_id`) so nothing is adopted implicitly. **Destroying this resource removes only the user assignments**; every other category stays as it is. Do not use it together with `github_enterprise_cost_center_resources` on the same cost center: the two would overlap. Before adding users the provider lists all active cost centers and refuses any user already held by another one instead of silently reassigning its billing; this check needs enterprise-wide visibility (an enterprise owner or billing manager token), because organization-owner tokens may see only part of the enterprise. Read ignores every resource type other than User, so Org, Repo, Team and unknown types never fail or change this resource.", Attributes: map[string]schema.Attribute{
		"id":              schema.StringAttribute{Computed: true, MarkdownDescription: "Stable identity: enterprise_slug:cost_center_id.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		"enterprise_slug": schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Enterprise account slug. Defaults to the provider-level enterprise_slug. Changing it replaces the resource.", Validators: []validator.String{enterpriseRule()}, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
		"cost_center_id":  schema.StringAttribute{Required: true, MarkdownDescription: "Opaque ID of the cost center. Changing it replaces the resource.", Validators: []validator.String{costCenterIDRule()}, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
		"users":           schema.SetAttribute{Optional: true, Computed: true, ElementType: types.StringType, Default: setdefault.StaticValue(types.SetValueMust(types.StringType, []attr.Value{})), Validators: []validator.Set{setRule{}}, MarkdownDescription: "Usernames assigned to the cost center. Names are opaque identifiers exactly as GitHub reports them; this provider does not check their format. Omitting the argument means none."},
	}}
}
func (r *costCenterUsersResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	applyEnterpriseSlugDefault(ctx, r.enterpriseSlug, req, resp)
}

func (r *costCenterUsersResource) observe(ctx context.Context, enterprise, id string) ([]string, error) {
	cc, err := r.client.CostCenter(ctx, enterprise, id)
	if err != nil {
		return nil, err
	}
	if costCenterArchived(cc) {
		return nil, errArchived
	}
	return usersOf(cc)
}

// refresh replaces the model's users with actual membership. On failure the
// model keeps its last known values.
func (r *costCenterUsersResource) refresh(ctx context.Context, m *costCenterUsersModel, ds *diag.Diagnostics) bool {
	users, err := r.observe(ctx, m.Enterprise.ValueString(), m.CostCenterID.ValueString())
	if err != nil {
		ds.AddError("Refresh cost center users", "Could not observe the cost center after a change; state keeps the last known users: "+err.Error())
		return false
	}
	d := m.setObserved(ctx, users)
	ds.Append(d...)
	return !d.HasError()
}

func (r *costCenterUsersResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data costCenterUsersModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ent, id := data.Enterprise.ValueString(), data.CostCenterID.ValueString()
	want, ds := data.desired(ctx)
	resp.Diagnostics.Append(ds...)
	current, err := r.observe(ctx, ent, id)
	if absent(err) {
		resp.Diagnostics.AddError("Cost center not found", "The cost center does not exist or is archived.")
	} else if err != nil {
		resp.Diagnostics.AddError("Read cost center users", err.Error())
	} else if len(current) > 0 {
		resp.Diagnostics.AddError("Existing cost center user assignments", "Import this cost center's users before managing them (`terraform import ... enterprise_slug:cost_center_id`). Creation will not adopt or overwrite existing user assignments.")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if err := preflightAssignments(ctx, r.client, ent, id, want); err != nil {
		resp.Diagnostics.AddError("Cost center assignment conflict", err.Error())
		return
	}
	data.ID = types.StringValue(joinID(ent, id))
	resp.Diagnostics.Append(data.setObserved(ctx, current)...) // verified-empty baseline, never the plan
	if err := writeAssignments(ctx, r.client, ent, id, client.CostCenterAssignments{}, want); err != nil {
		resp.Diagnostics.AddError("Assign cost center users", err.Error())
		r.refresh(ctx, &data, &resp.Diagnostics)
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
		return
	}
	r.refresh(ctx, &data, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
func (r *costCenterUsersResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data costCenterUsersModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	users, err := r.observe(ctx, data.Enterprise.ValueString(), data.CostCenterID.ValueString())
	if absent(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Read cost center users", err.Error())
		return
	}
	resp.Diagnostics.Append(data.setObserved(ctx, users)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
func (r *costCenterUsersResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data, old costCenterUsersModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ent, id := old.Enterprise.ValueString(), old.CostCenterID.ValueString()
	want, ds := data.desired(ctx)
	resp.Diagnostics.Append(ds...)
	if resp.Diagnostics.HasError() {
		return
	}
	current, err := r.observe(ctx, ent, id)
	if err != nil {
		resp.Diagnostics.AddError("Read cost center users", err.Error())
		return
	}
	add, remove, err := planChange(client.CostCenterAssignments{Users: current}, want)
	if err == nil {
		err = preflightAssignments(ctx, r.client, ent, id, add) // before any removal
	}
	if err != nil {
		resp.Diagnostics.AddError("Cost center assignment conflict", err.Error())
		return
	}
	if err := writeAssignments(ctx, r.client, ent, id, remove, add); err != nil {
		resp.Diagnostics.AddError("Update cost center users", err.Error())
		if r.refresh(ctx, &old, &resp.Diagnostics) {
			resp.Diagnostics.Append(resp.State.Set(ctx, &old)...)
		}
		return
	}
	data.ID, data.Enterprise = old.ID, old.Enterprise
	if !r.refresh(ctx, &data, &resp.Diagnostics) {
		return // prior state is kept
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
func (r *costCenterUsersResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data costCenterUsersModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ent, id := data.Enterprise.ValueString(), data.CostCenterID.ValueString()
	current, err := r.observe(ctx, ent, id)
	if absent(err) {
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Read cost center users", err.Error())
		return
	}
	// Only the observed users are removed: organizations, repositories and
	// enterprise teams of the same cost center are left alone.
	werr := r.client.RemoveCostCenterResources(ctx, ent, id, client.CostCenterAssignments{Users: current})
	after, oerr := r.observe(ctx, ent, id)
	switch {
	case absent(oerr) && (werr == nil || client.IsNotFound(werr)):
		return // parent confirmed gone or archived
	case werr != nil:
		resp.Diagnostics.AddError("Remove cost center users", werr.Error())
	case oerr != nil:
		resp.Diagnostics.AddError("Verify cost center users", "Removal was sent but the result could not be verified; state is kept: "+oerr.Error())
		return
	case len(after) > 0:
		resp.Diagnostics.AddError("Cost center users remain", "GitHub accepted the removal but user assignments remain; state now reflects actual membership.")
	default:
		return // other categories may remain; this resource does not manage them
	}
	if oerr == nil {
		resp.Diagnostics.Append(data.setObserved(ctx, after)...)
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}
func (r *costCenterUsersResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	enterprise, id, err := parseCostCenterImportID(req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("enterprise_slug"), enterprise)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cost_center_id"), id)...)
}
