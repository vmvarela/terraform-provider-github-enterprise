package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestSCIMIDValidation(t *testing.T) {
	for _, id := range []string{"", ".", "..", "AbC/1", "opaque:Mixed-Case", "123"} {
		var resp validator.StringResponse
		scimIDRule().ValidateString(context.Background(), validator.StringRequest{ConfigValue: types.StringValue(id)}, &resp)
		invalid := id == "" || id == "." || id == ".."
		if resp.Diagnostics.HasError() != invalid {
			t.Errorf("ID %q: diagnostics %v", id, resp.Diagnostics)
		}
	}
}

func readSCIMDataSource(t *testing.T, ds datasource.DataSource, model any) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	ctx := context.Background()
	var schemaResponse datasource.SchemaResponse
	ds.Schema(ctx, datasource.SchemaRequest{}, &schemaResponse)
	input := tfsdk.State{Schema: schemaResponse.Schema}
	if d := input.Set(ctx, model); d.HasError() {
		t.Fatal(d)
	}
	response := datasource.ReadResponse{State: tfsdk.State{Schema: schemaResponse.Schema}}
	ds.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config{Schema: schemaResponse.Schema, Raw: input.Raw}}, &response)
	if response.Diagnostics.HasError() {
		t.Log(response.Diagnostics)
	}
	return response.State, response.Diagnostics
}

func scimJSONHandler(t *testing.T, body string) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected %s", r.Method)
		}
		fmt.Fprint(w, body)
	}
}

func TestSCIMGroupLookupByNameFailsClosed(t *testing.T) {
	body := func(groups ...string) string {
		return `{"schemas":["urn:ietf:params:scim:api:messages:2.0:ListResponse"],"totalResults":` +
			fmt.Sprint(len(groups)) + `,"startIndex":1,"itemsPerPage":100,"Resources":[` + strings.Join(groups, ",") + `]}`
	}
	for _, tc := range []struct {
		name    string
		model   scimGroupDataModel
		body    string
		want    string
		wantErr string
	}{
		{"display name", scimGroupDataModel{DisplayName: types.StringValue(`Platform "Ops"`)}, body(`{"id":"g1","displayName":"Platform \"Ops\""}`), "g1", ""},
		{"external id", scimGroupDataModel{ExternalID: types.StringValue("idp-1")}, body(`{"id":"g2","externalId":"idp-1"}`), "g2", ""},
		{"ambiguous", scimGroupDataModel{DisplayName: types.StringValue("Platform")}, body(`{"id":"g1"}`, `{"id":"g2"}`), "", "2 SCIM groups match display_name Platform"},
		{"no match", scimGroupDataModel{DisplayName: types.StringValue("Platform")}, body(), "", "no SCIM group matches display_name Platform"},
		{"two keys", scimGroupDataModel{DisplayName: types.StringValue("a"), ExternalID: types.StringValue("b")}, body(), "", "set exactly one of"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var filter string
			c := lookupClient(t, func(w http.ResponseWriter, r *http.Request) {
				filter = r.URL.Query().Get("filter")
				fmt.Fprint(w, tc.body)
			})
			state, d := readSCIMDataSource(t, &scimGroupDataSource{configuredDataSource{client: c, enterpriseSlug: "acme"}}, tc.model)
			if tc.wantErr != "" {
				if !d.HasError() {
					t.Fatalf("read succeeded, want error %q", tc.wantErr)
				}
				if !strings.Contains(d.Errors()[0].Detail(), tc.wantErr) {
					t.Fatalf("diagnostics %q do not mention %q", d.Errors()[0].Detail(), tc.wantErr)
				}
				return
			}
			if d.HasError() {
				t.Fatalf("read failed: %s", d)
			}
			if filter == "" {
				t.Fatal("name lookup must send a filter")
			}
			var model scimGroupDataModel
			if d := state.Get(context.Background(), &model); d.HasError() {
				t.Fatal(d)
			}
			if model.SCIMGroupID.ValueString() != tc.want || model.ID.ValueString() != "acme:"+tc.want {
				t.Fatalf("resolved %q / %q, want %q", model.SCIMGroupID, model.ID, tc.want)
			}
		})
	}
}

func TestSCIMGroupPreservesNullOptionals(t *testing.T) {
	c := lookupClient(t, scimJSONHandler(t, `{"id":"grp-9f8b"}`))
	state, d := readSCIMDataSource(t, &scimGroupDataSource{configuredDataSource{client: c, enterpriseSlug: "acme"}}, scimGroupDataModel{SCIMGroupID: types.StringValue("grp-9f8b")})
	if d.HasError() {
		t.Fatal("read failed")
	}
	var model scimGroupDataModel
	if d := state.Get(context.Background(), &model); d.HasError() {
		t.Fatal(d)
	}
	if !model.ExternalID.IsNull() || !model.DisplayName.IsNull() {
		t.Fatalf("missing optional properties must stay null: %v %v", model.ExternalID, model.DisplayName)
	}
	if model.ID.ValueString() != "acme:grp-9f8b" {
		t.Fatalf("unexpected composite id %q", model.ID.ValueString())
	}
}

func TestSCIMUserPreservesExplicitInactive(t *testing.T) {
	c := lookupClient(t, scimJSONHandler(t, `{"id":"usr-4e5d","active":false}`))
	state, d := readSCIMDataSource(t, &scimUserDataSource{configuredDataSource{client: c, enterpriseSlug: "acme"}}, scimUserDataModel{SCIMUserID: types.StringValue("usr-4e5d")})
	if d.HasError() {
		t.Fatal("read failed")
	}
	var model scimUserDataModel
	if d := state.Get(context.Background(), &model); d.HasError() {
		t.Fatal(d)
	}
	if model.Active.IsNull() || model.Active.ValueBool() {
		t.Fatalf("explicit false must be preserved: %v", model.Active)
	}
	if !model.UserName.IsNull() {
		t.Fatalf("missing userName must stay null: %v", model.UserName)
	}
	if !model.FamilyName.IsNull() {
		t.Fatalf("missing name.familyName must stay null: %v", model.FamilyName)
	}
}

func TestSCIMUserFamilyName(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want types.String
	}{
		{"present", `{"id":"usr-1","name":{"givenName":"Ada","familyName":"García"}}`, types.StringValue("García")},
		{"absent name object", `{"id":"usr-1"}`, types.StringNull()},
		{"empty family name", `{"id":"usr-1","name":{"familyName":""}}`, types.StringNull()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state, d := readSCIMDataSource(t, &scimUserDataSource{configuredDataSource{client: lookupClient(t, scimJSONHandler(t, tc.body)), enterpriseSlug: "acme"}}, scimUserDataModel{SCIMUserID: types.StringValue("usr-1")})
			if d.HasError() {
				t.Fatal("read failed")
			}
			var model scimUserDataModel
			if d := state.Get(context.Background(), &model); d.HasError() {
				t.Fatal(d)
			}
			if !model.FamilyName.Equal(tc.want) {
				t.Fatalf("family_name %v, want %v", model.FamilyName, tc.want)
			}
		})
	}
}

func TestSCIMReadErrorsAreNotReportedAsMissingData(t *testing.T) {
	for _, list := range []bool{false, true} {
		t.Run(fmt.Sprintf("list=%t", list), func(t *testing.T) {
			c := lookupClient(t, func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "denied", http.StatusForbidden)
			})
			var ds datasource.DataSource
			var model any
			if list {
				ds, model = &scimGroupsDataSource{configuredDataSource{client: c, enterpriseSlug: "acme"}}, scimGroupsDataModel{Groups: types.ListNull(types.ObjectType{AttrTypes: scimGroupTypes}), Filter: types.StringNull()}
			} else {
				ds, model = &scimGroupDataSource{configuredDataSource{client: c, enterpriseSlug: "acme"}}, scimGroupDataModel{SCIMGroupID: types.StringValue("grp-9f8b")}
			}
			if _, d := readSCIMDataSource(t, ds, model); !d.HasError() {
				t.Fatal("permission failures must not be reported as data")
			}
		})
	}
}

func TestSCIMListsPreserveEmptyAndEscapedFilterIdentity(t *testing.T) {
	filter := `displayName eq "Platform & Ops"`
	var received string
	c := lookupClient(t, func(w http.ResponseWriter, r *http.Request) {
		received = r.URL.Query().Get("filter")
		fmt.Fprint(w, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:ListResponse"],"totalResults":0,"startIndex":1,"itemsPerPage":0,"Resources":[]}`)
	})
	state, d := readSCIMDataSource(t, &scimGroupsDataSource{configuredDataSource{client: c, enterpriseSlug: "acme"}}, scimGroupsDataModel{Filter: types.StringValue(filter), Groups: types.ListNull(types.ObjectType{AttrTypes: scimGroupTypes})})
	if d.HasError() {
		t.Fatal("read failed")
	}
	if received != filter {
		t.Fatalf("filter was not passed unchanged: %q", received)
	}
	var model scimGroupsDataModel
	if d := state.Get(context.Background(), &model); d.HasError() {
		t.Fatal(d)
	}
	if model.Groups.IsNull() || len(model.Groups.Elements()) != 0 {
		t.Fatalf("empty matches must be an empty list: %v", model.Groups)
	}
	want := "acme:groups?filter=" + url.QueryEscape(filter)
	if model.ID.ValueString() != want {
		t.Fatalf("query id %q, want %q", model.ID.ValueString(), want)
	}
}

func TestSCIMEnterpriseInheritsAndOverrides(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configured types.String
		want       string
	}{
		{"inherited", types.StringNull(), "acme"},
		{"override", types.StringValue("other"), "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fields []string
			c := lookupClient(t, func(w http.ResponseWriter, r *http.Request) {
				fields = strings.Split(strings.Trim(r.URL.Path, "/"), "/")
				fmt.Fprint(w, `{"id":"grp-9f8b"}`)
			})
			state, d := readSCIMDataSource(t, &scimGroupDataSource{configuredDataSource{client: c, enterpriseSlug: "acme"}}, scimGroupDataModel{Enterprise: tc.configured, SCIMGroupID: types.StringValue("grp-9f8b")})
			if d.HasError() {
				t.Fatal("read failed")
			}
			if !strings.Contains(strings.Join(fields, "/"), "/enterprises/"+tc.want+"/") {
				t.Fatalf("request did not use %q: %v", tc.want, fields)
			}
			var model scimGroupDataModel
			if d := state.Get(context.Background(), &model); d.HasError() {
				t.Fatal(d)
			}
			if model.Enterprise.ValueString() != tc.want || !strings.HasPrefix(model.ID.ValueString(), tc.want+idSeparator) {
				t.Fatalf("unexpected scope %q / %q", model.Enterprise, model.ID)
			}
		})
	}
}
