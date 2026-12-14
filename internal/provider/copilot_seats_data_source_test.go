package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestCopilotSeatsDataSourceFiltersAndSortsByStableUserID(t *testing.T) {
	c := budgetTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/enterprises/acme/copilot/billing/seats" || r.URL.Query().Get("per_page") != "100" {
			t.Errorf("unexpected request %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		fmt.Fprint(w, `{"total_seats":4,"seats":[
			{"assignee":{"id":8,"login":"other"},"organization":{"login":"elsewhere"},"created_at":"2026-01-03T00:00:00Z"},
			{"assignee":null,"organization":{"login":"elsewhere"},"created_at":"2026-01-04T00:00:00Z"},
			{"assignee":null,"organization":null,"created_at":"2026-01-05T00:00:00Z"},
			{"assignee":{"id":7,"login":"octocat"},"organization":{"login":"octo-org"},"created_at":"2026-01-02T00:00:00Z","pending_cancellation_date":"2026-02-01"},
			{"assignee":{"id":3,"login":"hubot"},"organization":{"login":"OCTO-ORG"},"plan_type":"business","created_at":"2026-01-01T00:00:00Z"}
		]}`)
	})
	ds := &copilotSeatsDataSource{configuredDataSource{client: c}}
	state, resp := readBudgetDataSource(t, ds, copilotSeatsDataModel{
		Enterprise: types.StringValue("acme"), Organization: types.StringValue("octo-org"),
		ID: types.StringNull(), TotalSeats: types.Int64Null(),
		Seats: types.ListNull(types.ObjectType{AttrTypes: copilotSeatTypes}),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var got copilotSeatsDataModel
	state.Get(context.Background(), &got)
	if got.TotalSeats.ValueInt64() != 2 || got.ID.ValueString() != "acme:octo-org:copilot_seats" {
		t.Fatalf("total=%d id=%s", got.TotalSeats.ValueInt64(), got.ID.ValueString())
	}
	seats := got.Seats.Elements()
	if got.Seats.IsNull() || len(seats) != 2 {
		t.Fatalf("seats = %v", got.Seats)
	}
	first := seats[0].(types.Object).Attributes()
	second := seats[1].(types.Object).Attributes()
	if id := first["user_id"].(types.Int64).ValueInt64(); id != 3 {
		t.Errorf("first user_id = %d, want 3", id)
	}
	if id := second["user_id"].(types.Int64).ValueInt64(); id != 7 {
		t.Errorf("second user_id = %d, want 7", id)
	}
	if date := second["pending_cancellation_date"].(types.String); date.IsNull() || date.ValueString() != "2026-02-01" {
		t.Errorf("pending_cancellation_date = %v", date)
	}
	if plan := first["plan_type"].(types.String); plan.IsNull() || plan.ValueString() != "business" {
		t.Errorf("plan_type = %v", plan)
	}
	if _, ok := first["activity"]; ok {
		t.Fatal("activity telemetry must not be exposed")
	}
}

func TestCopilotSeatsDataSourceRejectsMatchingRecordWithoutAssignee(t *testing.T) {
	c := budgetTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"total_seats":1,"seats":[{"assignee":null,"organization":{"login":"octo-org"},"created_at":"2026-01-02T00:00:00Z"}]}`)
	})
	ds := &copilotSeatsDataSource{configuredDataSource{client: c}}
	state, resp := readBudgetDataSource(t, ds, copilotSeatsDataModel{
		Enterprise: types.StringValue("acme"), Organization: types.StringValue("octo-org"),
		ID: types.StringNull(), TotalSeats: types.Int64Null(),
		Seats: types.ListNull(types.ObjectType{AttrTypes: copilotSeatTypes}),
	})
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "incomplete") {
		t.Fatalf("diagnostics = %v", resp.Diagnostics)
	}
	if !state.Raw.IsNull() {
		t.Fatal("wrote partial state after matching record without an assignee")
	}
}

func TestOrganizationLoginRule(t *testing.T) {
	valid39 := strings.Repeat("a", 39)
	for _, test := range []struct {
		value     string
		wantError bool
	}{
		{value: "octo-org"},
		{value: "Octo-Org1"},
		{value: valid39},
		{value: "", wantError: true},
		{value: " octo-org", wantError: true},
		{value: "octo-org ", wantError: true},
		{value: "octo org", wantError: true},
		{value: "https://github.com/octo-org", wantError: true},
		{value: "octo-org/path", wantError: true},
		{value: "-octo-org", wantError: true},
		{value: "octo-org-", wantError: true},
		{value: "octo--org", wantError: true},
		{value: strings.Repeat("a", 40), wantError: true},
	} {
		t.Run(test.value, func(t *testing.T) {
			var resp validator.StringResponse
			organizationLoginRule().ValidateString(context.Background(), validator.StringRequest{
				ConfigValue: types.StringValue(test.value),
			}, &resp)
			if resp.Diagnostics.HasError() != test.wantError {
				t.Errorf("%q: hasError=%t, want %t", test.value, resp.Diagnostics.HasError(), test.wantError)
			}
		})
	}
}

func TestCopilotSeatsDataSourceKeepsUserIDWhenLoginChanges(t *testing.T) {
	login := "old-login"
	c := budgetTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"total_seats":1,"seats":[{"assignee":{"id":7,"login":%q},"organization":{"login":"octo-org"},"created_at":"2026-01-02T00:00:00Z"}]}`, login)
	})
	ds := &copilotSeatsDataSource{configuredDataSource{client: c}}
	read := func() copilotSeatsDataModel {
		state, resp := readBudgetDataSource(t, ds, copilotSeatsDataModel{
			Enterprise: types.StringValue("acme"), Organization: types.StringValue("octo-org"),
			ID: types.StringNull(), TotalSeats: types.Int64Null(),
			Seats: types.ListNull(types.ObjectType{AttrTypes: copilotSeatTypes}),
		})
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		var got copilotSeatsDataModel
		state.Get(context.Background(), &got)
		return got
	}

	before := read()
	login = "new-login"
	after := read()
	beforeSeat := before.Seats.Elements()[0].(types.Object).Attributes()
	afterSeat := after.Seats.Elements()[0].(types.Object).Attributes()
	if beforeSeat["user_id"].(types.Int64).ValueInt64() != afterSeat["user_id"].(types.Int64).ValueInt64() ||
		beforeSeat["login"].(types.String).ValueString() == afterSeat["login"].(types.String).ValueString() {
		t.Fatalf("seat identity did not survive the username change: before=%v after=%v", beforeSeat, afterSeat)
	}
}

func TestCopilotSeatsDataSourceEmptyResultIsNotNull(t *testing.T) {
	c := budgetTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"total_seats":0,"seats":[]}`)
	})
	ds := &copilotSeatsDataSource{configuredDataSource{client: c}}
	state, resp := readBudgetDataSource(t, ds, copilotSeatsDataModel{
		Enterprise: types.StringValue("acme"), Organization: types.StringValue("octo-org"),
		ID: types.StringNull(), TotalSeats: types.Int64Null(),
		Seats: types.ListNull(types.ObjectType{AttrTypes: copilotSeatTypes}),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var got copilotSeatsDataModel
	state.Get(context.Background(), &got)
	if got.Seats.IsNull() || got.Seats.String() != "[]" || got.TotalSeats.ValueInt64() != 0 {
		t.Errorf("seats=%v total=%d", got.Seats, got.TotalSeats.ValueInt64())
	}
}

func TestCopilotSeatsDataSourceRejectsDuplicateOrgAssignments(t *testing.T) {
	c := budgetTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"total_seats":1,"seats":[
			{"assignee":{"id":7,"login":"octocat"},"organization":{"login":"octo-org"},"created_at":"2026-01-02T00:00:00Z"},
			{"assignee":{"id":7,"login":"octocat"},"organization":{"login":"octo-org"},"created_at":"2026-01-02T00:00:00Z"}
		]}`)
	})
	ds := &copilotSeatsDataSource{configuredDataSource{client: c}}
	state, resp := readBudgetDataSource(t, ds, copilotSeatsDataModel{
		Enterprise: types.StringValue("acme"), Organization: types.StringValue("octo-org"),
		ID: types.StringNull(), TotalSeats: types.Int64Null(),
		Seats: types.ListNull(types.ObjectType{AttrTypes: copilotSeatTypes}),
	})
	if !resp.Diagnostics.HasError() || resp.Diagnostics.Errors()[0].Summary() != "Duplicate Copilot seat assignment" {
		t.Fatalf("diagnostics = %v", resp.Diagnostics)
	}
	if !state.Raw.IsNull() {
		t.Fatal("wrote partial state after duplicate assignment")
	}
}
