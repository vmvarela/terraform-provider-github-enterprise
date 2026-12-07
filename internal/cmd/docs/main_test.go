package main

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestWriteAttrRowsNested(t *testing.T) {
	attrs := []*tfprotov6.SchemaAttribute{
		{
			Name:        "usage_items",
			Description: "Usage rows in API order.",
			NestedType: &tfprotov6.SchemaObject{
				Nesting: tfprotov6.SchemaObjectNestingModeList,
				Attributes: []*tfprotov6.SchemaAttribute{
					{Name: "net_amount", Type: tftypes.String, Description: "Net amount | before taxes.", Computed: true},
					{Name: "aaa_first", Type: tftypes.String, Description: "Sorted before net_amount.", Computed: true},
					{Name: "cost_center_id", Type: tftypes.String, Description: "Owning cost center.", Computed: true},
				},
			},
			Computed: true,
		},
		{
			Name:        "cost_centers",
			Description: "Cost centers in API order.",
			NestedType: &tfprotov6.SchemaObject{
				Nesting: tfprotov6.SchemaObjectNestingModeList,
				Attributes: []*tfprotov6.SchemaAttribute{
					{Name: "resources", Description: "Resources assigned.", NestedType: &tfprotov6.SchemaObject{
						Nesting: tfprotov6.SchemaObjectNestingModeList,
						Attributes: []*tfprotov6.SchemaAttribute{
							{Name: "name", Type: tftypes.String, Description: "Resource name.", Computed: true},
						},
					}, Computed: true},
					{Name: "cost_center_id", Type: tftypes.String, Description: "Cost center ID.", Computed: true},
				},
			},
			Computed: true,
		},
		{Name: "plain", Type: tftypes.String, Description: "Not nested.", Optional: true},
	}

	var out strings.Builder
	writeAttrRows(&out, attrs, "")
	got := out.String()

	want := "" +
		"| `cost_centers` | `list(object)` | Read-only | Cost centers in API order. |\n" +
		"| `cost_centers.cost_center_id` | `String` | Read-only | Cost center ID. |\n" +
		"| `cost_centers.resources` | `list(object)` | Read-only | Resources assigned. |\n" +
		"| `cost_centers.resources.name` | `String` | Read-only | Resource name. |\n" +
		"| `plain` | `String` | Optional | Not nested. |\n" +
		"| `usage_items` | `list(object)` | Read-only | Usage rows in API order. |\n" +
		"| `usage_items.aaa_first` | `String` | Read-only | Sorted before net_amount. |\n" +
		"| `usage_items.cost_center_id` | `String` | Read-only | Owning cost center. |\n" +
		"| `usage_items.net_amount` | `String` | Read-only | Net amount \\| before taxes. |\n"
	if got != want {
		t.Errorf("writeAttrRows output mismatch\n--- got ---\n%s--- want ---\n%s", got, want)
	}
}
