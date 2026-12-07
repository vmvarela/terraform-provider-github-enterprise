package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-github/v93/github"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/vmvarela/terraform-provider-github-enterprise/internal/client"
)

func TestPartialOrganizationUpdateRetainsObservedState(t *testing.T) {
	ctx := context.Background()
	api, base := newAPI(t)
	api.store("acme").team = &github.EnterpriseTeam{ID: 42, Name: "Platform", Slug: "ent:platform", OrganizationSelectionType: new("selected")}
	api.store("acme").orgs["org-one"] = true
	api.failRemoval = true
	c, err := client.New(base, "mock-token", client.DefaultAPIVersion)
	if err != nil {
		t.Fatal(err)
	}
	r := &organizationsResource{configuredResource{client: c}}
	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	oldSet, ds := types.SetValueFrom(ctx, types.StringType, []string{"org-one"})
	if ds.HasError() {
		t.Fatal(ds)
	}
	newSet, ds := types.SetValueFrom(ctx, types.StringType, []string{"org-two"})
	if ds.HasError() {
		t.Fatal(ds)
	}
	old := organizationsModel{ID: types.StringValue("acme:42"), Enterprise: types.StringValue("acme"), TeamID: types.Int64Value(42), Organizations: oldSet}
	planned := old
	planned.Organizations = newSet
	state := tfsdk.State{Schema: schemaResp.Schema}
	if ds := state.Set(ctx, &old); ds.HasError() {
		t.Fatal(ds)
	}
	planState := tfsdk.State{Schema: schemaResp.Schema}
	if ds := planState.Set(ctx, &planned); ds.HasError() {
		t.Fatal(ds)
	}
	plan := tfsdk.Plan{Schema: schemaResp.Schema, Raw: planState.Raw}
	first := resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, &first)
	if !first.Diagnostics.HasError() {
		t.Fatal("expected partial failure")
	}
	var observed organizationsModel
	if ds := first.State.Get(ctx, &observed); ds.HasError() {
		t.Fatal(ds)
	}
	if len(observed.Organizations.Elements()) != 2 {
		t.Fatalf("partial state not retained: %v", observed.Organizations)
	}
	second := resource.UpdateResponse{State: first.State}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: first.State}, &second)
	if second.Diagnostics.HasError() {
		t.Fatal(second.Diagnostics)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.store("acme").orgs) != 1 || !api.store("acme").orgs["org-two"] {
		t.Fatalf("retry failed to reconcile: %v", api.store("acme").orgs)
	}
}

func TestForbiddenTeamReadKeepsState(t *testing.T) {
	ctx := context.Background()
	api, base := newAPI(t)
	api.deny = true
	c, err := client.New(base, "mock-token", client.DefaultAPIVersion)
	if err != nil {
		t.Fatal(err)
	}
	r := &teamResource{configuredResource{client: c}}
	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	data := teamModel{ID: types.StringValue("acme:42"), Enterprise: types.StringValue("acme"), TeamID: types.Int64Value(42), Slug: types.StringValue("ent:platform"), Name: types.StringValue("Platform"), Description: types.StringValue(""), GroupID: types.StringValue(""), Selection: types.StringValue("disabled")}
	state := tfsdk.State{Schema: schemaResp.Schema}
	if ds := state.Set(ctx, &data); ds.HasError() {
		t.Fatal(ds)
	}
	response := resource.ReadResponse{State: state}
	r.Read(ctx, resource.ReadRequest{State: state}, &response)
	if !response.Diagnostics.HasError() || !response.State.Raw.Equal(state.Raw) {
		t.Fatal("permission error dropped or modified resource state")
	}
}

func TestMissingTeamReadRemovesState(t *testing.T) {
	ctx := context.Background()
	_, base := newAPI(t)
	c, err := client.New(base, "mock-token", client.DefaultAPIVersion)
	if err != nil {
		t.Fatal(err)
	}
	r := &teamResource{configuredResource{client: c}}
	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	data := teamModel{ID: types.StringValue("acme:42"), Enterprise: types.StringValue("acme"), TeamID: types.Int64Value(42), Slug: types.StringValue("ent:platform"), Name: types.StringValue("Platform"), Description: types.StringValue(""), GroupID: types.StringValue(""), Selection: types.StringValue("disabled")}
	state := tfsdk.State{Schema: schemaResp.Schema}
	if ds := state.Set(ctx, &data); ds.HasError() {
		t.Fatal(ds)
	}
	response := resource.ReadResponse{State: state}
	r.Read(ctx, resource.ReadRequest{State: state}, &response)
	if response.Diagnostics.HasError() || !response.State.Raw.IsNull() {
		t.Fatalf("missing team was not removed: %v", response.Diagnostics)
	}
}

// A PATCH that answers with a foreign ID or an empty slug must fail with the
// unexpected-identity diagnostic without touching state: exactly one PATCH is
// sent and the response state keeps the original description and stays
// byte-identical to the input state, although the plan changed it.
func TestUnexpectedTeamUpdateKeepsState(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		patch string
	}{
		{"foreign-id", `{"id":99,"slug":"ent:platform"}`},
		{"empty-slug", `{"id":42,"slug":""}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			patches := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method {
				case http.MethodGet:
					fmt.Fprint(w, `{"id":42,"slug":"ent:platform","name":"Platform","organization_selection_type":"disabled"}`)
				case http.MethodPatch:
					patches++
					fmt.Fprint(w, tc.patch)
				default:
					w.WriteHeader(http.StatusMethodNotAllowed)
				}
			}))
			t.Cleanup(srv.Close)
			c, err := client.New(srv.URL+"/", "mock-token", client.DefaultAPIVersion)
			if err != nil {
				t.Fatal(err)
			}
			r := &teamResource{configuredResource{client: c}}
			var schemaResp resource.SchemaResponse
			r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
			data := teamModel{ID: types.StringValue("acme:42"), Enterprise: types.StringValue("acme"), TeamID: types.Int64Value(42), Slug: types.StringValue("ent:platform"), Name: types.StringValue("Platform"), Description: types.StringValue(""), GroupID: types.StringValue(""), Selection: types.StringValue("disabled")}
			state := tfsdk.State{Schema: schemaResp.Schema}
			if ds := state.Set(ctx, &data); ds.HasError() {
				t.Fatal(ds)
			}
			// The plan deliberately differs from the state: writing the plan
			// into the response state before the identity check would then be
			// visible instead of passing vacuously.
			planned := data
			planned.Description = types.StringValue("changed")
			plan := tfsdk.State{Schema: schemaResp.Schema}
			if ds := plan.Set(ctx, &planned); ds.HasError() {
				t.Fatal(ds)
			}
			response := resource.UpdateResponse{State: state}
			r.Update(ctx, resource.UpdateRequest{
				Plan:  tfsdk.Plan{Schema: schemaResp.Schema, Raw: plan.Raw},
				State: state,
			}, &response)
			if !response.Diagnostics.HasError() {
				t.Fatal("an unexpected team identity was accepted")
			}
			diagnosed := false
			for _, d := range response.Diagnostics.Errors() {
				if d.Summary() == "Unexpected enterprise team identity" {
					diagnosed = true
				}
			}
			if !diagnosed {
				t.Fatalf("missing unexpected-identity diagnostic: %v", response.Diagnostics)
			}
			if !response.State.Raw.Equal(state.Raw) {
				t.Fatal("a rejected update changed state")
			}
			var after teamModel
			if ds := response.State.Get(ctx, &after); ds.HasError() {
				t.Fatal(ds)
			}
			if after.Description.ValueString() != "" {
				t.Fatalf("state description = %q, want the original empty value", after.Description.ValueString())
			}
			if patches != 1 {
				t.Fatalf("sent %d PATCH requests, want exactly 1", patches)
			}
		})
	}
}
