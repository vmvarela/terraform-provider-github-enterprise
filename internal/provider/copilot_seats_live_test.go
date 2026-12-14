package provider

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

var unsafeAccOutputSettings = []string{
	"TF_ACC_PERSIST_WORKING_DIR",
	"TF_LOG", "TF_LOG_PATH", "TF_LOG_CORE", "TF_LOG_PROVIDER", "TF_LOG_SDK",
	"TF_LOG_SDK_HELPER_RESOURCE", "TF_LOG_SDK_PROTO_DATA_DIR",
	"TF_ACC_LOG", "TF_ACC_LOG_PATH", "TF_LOG_PATH_MASK",
}

func unsafeAccOutputSetting() string {
	for _, key := range unsafeAccOutputSettings {
		if os.Getenv(key) != "" {
			return key
		}
	}
	return ""
}

func TestCopilotSeatsLiveOutputGuardRejectsSensitiveSettings(t *testing.T) {
	for _, key := range []string{"TF_ACC_PERSIST_WORKING_DIR", "TF_LOG_SDK_PROTO_DATA_DIR"} {
		t.Run(key, func(t *testing.T) {
			for _, setting := range unsafeAccOutputSettings {
				t.Setenv(setting, "")
			}
			t.Setenv(key, "enabled")
			if got := unsafeAccOutputSetting(); got != key {
				t.Fatalf("unsafeAccOutputSetting() = %q, want %q", got, key)
			}
		})
	}
}

// TestAccCopilotSeatsDataSource performs a confirmed, plan-only test. Its plans
// may contain personal seat details, so it checks only the aggregate count and
// refuses to persist Terraform's working directory.
func TestAccCopilotSeatsDataSource(t *testing.T) {
	enterprise := liveGate(t)
	organization := liveFixture(t, "GITHUB_ENTERPRISE_TEST_COPILOT_ORGANIZATION")
	if organization == "" {
		t.Skip("Set GITHUB_ENTERPRISE_TEST_COPILOT_ORGANIZATION and its _CONFIRM variable to run this read-only test")
	}
	if key := unsafeAccOutputSetting(); key != "" {
		t.Fatalf("%s must be unset; Terraform trace or persisted output can contain personal seat details", key)
	}
	requireTerraform(t)
	t.Setenv("TF_ACC_PROVIDER_HOST", "registry.terraform.io")
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vmvarela")

	config := fmt.Sprintf(`
provider "github-enterprise" {
  base_url = %q
}

data "github_enterprise_copilot_seats" "test" {
  provider        = github-enterprise
  enterprise_slug = %q
  organization    = %q
}
output "copilot_seat_count" {
  value = data.github_enterprise_copilot_seats.test.total_seats
}
`, liveBaseURL(t), enterprise, organization)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config:             config,
			PlanOnly:           true,
			ExpectNonEmptyPlan: true,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PostApplyPreRefresh: []plancheck.PlanCheck{
					plancheck.ExpectKnownOutputValue("copilot_seat_count", knownvalue.NotNull()),
				},
			},
		}},
	})
}
