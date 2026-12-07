package provider

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/vmvarela/terraform-provider-github-enterprise/internal/client"
)

// idpFixtures are the dedicated identity-provider fixtures the group-link
// suite requires: two distinct SCIM groups and one disposable direct user
// that is a member of neither.
type idpFixtures struct {
	groupA, groupB, user string
}

// idpGroupGate makes every opt-in decision of TestAccTeamGroupLink against an
// injectable environment. It mirrors liveGate (TF_ACC exactly "1", enterprise
// slug plus its exact confirmation) and adds the IdP fixture confirmations,
// refusing empty or equal fixture values before any request would be made.
// A non-empty skip means "do not run"; a non-empty err means "refuse". The
// offline tests call this same function, so the guard they prove is the guard
// the live suite runs.
func idpGroupGate(getenv func(string) string) (enterprise string, fixtures idpFixtures, skip string, err error) {
	if getenv("TF_ACC") != "1" {
		return "", idpFixtures{}, "Set TF_ACC=1 (exactly; any other value skips) to run live acceptance tests", nil
	}
	enterprise = getenv("GITHUB_ENTERPRISE_SLUG")
	if enterprise == "" {
		return "", idpFixtures{}, "", fmt.Errorf("GITHUB_ENTERPRISE_SLUG is required")
	}
	if confirm := getenv("GITHUB_ENTERPRISE_TEST_CONFIRM"); confirm != enterprise {
		return "", idpFixtures{}, "", fmt.Errorf("GITHUB_ENTERPRISE_TEST_CONFIRM must be set to exactly %q in the same command to confirm the intended enterprise", enterprise)
	}
	values := map[string]string{}
	for _, key := range []string{"GITHUB_ENTERPRISE_TEST_IDP_GROUP_A", "GITHUB_ENTERPRISE_TEST_IDP_GROUP_B", "GITHUB_ENTERPRISE_TEST_IDP_USER"} {
		value := getenv(key)
		if value == "" {
			return "", idpFixtures{}, "", fmt.Errorf("%s is required", key)
		}
		if confirm := getenv(key + "_CONFIRM"); confirm != value {
			return "", idpFixtures{}, "", fmt.Errorf("%s_CONFIRM must equal %s exactly to confirm a disposable fixture", key, key)
		}
		values[key] = value
	}
	if values["GITHUB_ENTERPRISE_TEST_IDP_GROUP_A"] == values["GITHUB_ENTERPRISE_TEST_IDP_GROUP_B"] {
		return "", idpFixtures{}, "", fmt.Errorf("GITHUB_ENTERPRISE_TEST_IDP_GROUP_A and GITHUB_ENTERPRISE_TEST_IDP_GROUP_B must be two distinct groups")
	}
	return enterprise, idpFixtures{
		groupA: values["GITHUB_ENTERPRISE_TEST_IDP_GROUP_A"],
		groupB: values["GITHUB_ENTERPRISE_TEST_IDP_GROUP_B"],
		user:   values["GITHUB_ENTERPRISE_TEST_IDP_USER"],
	}, "", nil
}

// addDirectMember approves the fixture user as a direct member of the
// test-created team and verifies the membership is present before any group
// is linked. It only ever writes to the team this test created.
func addDirectMember(c *client.Client, enterprise string, created *liveTeam, username string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		if created.id <= 0 {
			return fmt.Errorf("no test-created team ID to add a member to")
		}
		if _, err := c.AddMember(context.Background(), enterprise, created.id, username); err != nil {
			return fmt.Errorf("add approved direct member: %w", err)
		}
		if _, err := c.Membership(context.Background(), enterprise, created.id, username); err != nil {
			return fmt.Errorf("direct member must be present before linking: %w", err)
		}
		return nil
	}
}

// checkTeamExistsWithGroup resolves the test-created team by identity — the
// same protection checkTeamExists provides — and additionally asserts the
// group link the API itself reports, so a server-side link is caught directly
// instead of only through Terraform state. It never writes.
func checkTeamExistsWithGroup(c *client.Client, enterprise string, created *liveTeam, wantGroup string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		if created.id <= 0 {
			return fmt.Errorf("no test-created team ID to check")
		}
		team, err := c.FindTeam(context.Background(), enterprise, created.id, created.slug)
		if err != nil {
			return fmt.Errorf("test team %d must still exist: %w", created.id, err)
		}
		if team.GroupID != wantGroup {
			return fmt.Errorf("API reports group_id %q for team %d, want %q", team.GroupID, created.id, wantGroup)
		}
		return nil
	}
}

// observeDirectMember records whether the fixture user is still a direct
// member after a transition. Linking may replace direct members
// server-side, so this is an observation for the live record: it never
// asserts the outcome, and a 403, 5xx or timeout is reported as
// inconclusive rather than as absence.
func observeDirectMember(t *testing.T, c *client.Client, enterprise string, created *liveTeam, username string) resource.TestCheckFunc {
	t.Helper()
	return func(_ *terraform.State) error {
		if created.id <= 0 {
			return fmt.Errorf("no test-created team ID to observe")
		}
		_, err := c.Membership(context.Background(), enterprise, created.id, username)
		switch {
		case err == nil:
			t.Logf("team %d: direct member is present after the transition", created.id)
		case client.IsNotFound(err):
			t.Logf("team %d: direct member is absent after the transition", created.id)
		default:
			t.Logf("team %d: direct member observation is inconclusive: %v", created.id, err)
		}
		return nil
	}
}

// TestAccTeamGroupLink links a test-created team to one IdP group, switches
// it to a second group and unlinks it, resolving the team by identity before
// every update and teardown, asserting after each transition the group link
// the API itself reports, and observing whether the direct member approved
// before the link survived. It is opt-in and fail-closed: nothing below runs
// without TF_ACC=1, the enterprise confirmation and all six fixture
// variables, and the API host must be GitHub Enterprise Cloud. This suite has
// never been executed against a real enterprise; no live result exists for it.
func TestAccTeamGroupLink(t *testing.T) {
	enterprise, fixtures, skip, err := idpGroupGate(os.Getenv)
	if skip != "" {
		t.Skip(skip)
	}
	if err != nil {
		t.Fatal(err)
	}
	base := liveBaseURL(t)
	c := liveClient(t)
	baseline := teamBaseline(t, c, enterprise)
	created := &liveTeam{}
	name := "tf-acc-" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)

	// Fixture verification: both IdP groups must be readable with the
	// configured credential before anything is created.
	preflight := fmt.Sprintf(`provider "github-enterprise" {
  base_url = %q
}
data "github_enterprise_scim_group" "a" {
  provider        = github-enterprise
  enterprise_slug = %q
  scim_group_id   = %q
}
data "github_enterprise_scim_group" "b" {
  provider        = github-enterprise
  enterprise_slug = %q
  scim_group_id   = %q
}`, base, enterprise, fixtures.groupA, enterprise, fixtures.groupB)

	teamCfg := func(group, description string) string {
		return fmt.Sprintf(`provider "github-enterprise" {
  base_url = %q
}
resource "github_enterprise_team" "test" {
  provider = github-enterprise

  enterprise_slug = %q
  name            = %q
  description     = %q
  group_id        = %q
}`, base, enterprise, name, description, group)
	}

	observe := observeDirectMember(t, c, enterprise, created, fixtures.user)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		CheckDestroy:             checkTeamGone(c, enterprise, created),
		Steps: []resource.TestStep{
			{Config: preflight, Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("data.github_enterprise_scim_group.a", "scim_group_id", fixtures.groupA),
				resource.TestCheckResourceAttr("data.github_enterprise_scim_group.b", "scim_group_id", fixtures.groupB),
			)},
			// Create the team, accept only an ID absent from the baseline,
			// resolve it by identity and confirm the API reports no link,
			// then add the approved direct member while no group is linked.
			{Config: teamCfg("", ""), Check: resource.ComposeTestCheckFunc(
				captureTeam(created),
				checkNewTeamID(created, baseline),
				checkTeamExistsWithGroup(c, enterprise, created, ""),
				addDirectMember(c, enterprise, created, fixtures.user),
			)},
			// Link group A; the API-side link is asserted directly, and
			// whether GitHub kept the direct member is observed below,
			// never assumed.
			{Config: teamCfg(fixtures.groupA, ""), Check: resource.ComposeTestCheckFunc(
				checkTeamIDStable(created),
				checkTeamExistsWithGroup(c, enterprise, created, fixtures.groupA),
				resource.TestCheckResourceAttr("github_enterprise_team.test", "group_id", fixtures.groupA),
				observe,
			)},
			// An innocuous update while linked to A.
			{Config: teamCfg(fixtures.groupA, "linked"), Check: resource.ComposeTestCheckFunc(
				checkTeamIDStable(created),
				checkTeamExistsWithGroup(c, enterprise, created, fixtures.groupA),
				resource.TestCheckResourceAttr("github_enterprise_team.test", "group_id", fixtures.groupA),
				observe,
			)},
			// Switch to group B.
			{Config: teamCfg(fixtures.groupB, "linked"), Check: resource.ComposeTestCheckFunc(
				checkTeamIDStable(created),
				checkTeamExistsWithGroup(c, enterprise, created, fixtures.groupB),
				resource.TestCheckResourceAttr("github_enterprise_team.test", "group_id", fixtures.groupB),
				observe,
			)},
			// Unlink with an explicit empty group_id.
			{Config: teamCfg("", "linked"), Check: resource.ComposeTestCheckFunc(
				checkTeamIDStable(created),
				checkTeamExistsWithGroup(c, enterprise, created, ""),
				resource.TestCheckResourceAttr("github_enterprise_team.test", "group_id", ""),
				observe,
			)},
		},
	})
}

// Offline guard tests: idpGroupGate and the baseline refusal run against
// injected environments and a fake state, with no network access.
func TestIDPGroupGateOffline(t *testing.T) {
	valid := map[string]string{
		"TF_ACC":                                     "1",
		"GITHUB_ENTERPRISE_SLUG":                     "acme",
		"GITHUB_ENTERPRISE_TEST_CONFIRM":             "acme",
		"GITHUB_ENTERPRISE_TEST_IDP_GROUP_A":         "group-a",
		"GITHUB_ENTERPRISE_TEST_IDP_GROUP_A_CONFIRM": "group-a",
		"GITHUB_ENTERPRISE_TEST_IDP_GROUP_B":         "group-b",
		"GITHUB_ENTERPRISE_TEST_IDP_GROUP_B_CONFIRM": "group-b",
		"GITHUB_ENTERPRISE_TEST_IDP_USER":            "octocat",
		"GITHUB_ENTERPRISE_TEST_IDP_USER_CONFIRM":    "octocat",
	}
	lookup := func(m map[string]string) func(string) string {
		return func(key string) string { return m[key] }
	}
	clone := func() map[string]string {
		m := make(map[string]string, len(valid))
		for k, v := range valid {
			m[k] = v
		}
		return m
	}

	t.Run("TF_ACC=0 skips before anything else", func(t *testing.T) {
		_, _, skip, err := idpGroupGate(lookup(map[string]string{"TF_ACC": "0"}))
		if err != nil || skip == "" {
			t.Fatalf("skip=%q err=%v, want a skip without error", skip, err)
		}
	})

	t.Run("unset TF_ACC skips", func(t *testing.T) {
		_, _, skip, err := idpGroupGate(lookup(map[string]string{}))
		if err != nil || skip == "" {
			t.Fatalf("skip=%q err=%v, want a skip without error", skip, err)
		}
	})

	t.Run("valid fixtures are accepted", func(t *testing.T) {
		enterprise, fixtures, skip, err := idpGroupGate(lookup(valid))
		if err != nil || skip != "" {
			t.Fatalf("skip=%q err=%v", skip, err)
		}
		if enterprise != "acme" || fixtures.groupA != "group-a" || fixtures.groupB != "group-b" || fixtures.user != "octocat" {
			t.Fatalf("gate returned %q %+v", enterprise, fixtures)
		}
	})

	t.Run("missing enterprise confirmation is refused", func(t *testing.T) {
		m := clone()
		delete(m, "GITHUB_ENTERPRISE_TEST_CONFIRM")
		_, _, skip, err := idpGroupGate(lookup(m))
		if err == nil || skip != "" {
			t.Fatalf("skip=%q err=%v, want a refusal", skip, err)
		}
	})

	for _, key := range []string{
		"GITHUB_ENTERPRISE_TEST_IDP_GROUP_A",
		"GITHUB_ENTERPRISE_TEST_IDP_GROUP_B",
		"GITHUB_ENTERPRISE_TEST_IDP_USER",
	} {
		t.Run("missing confirmation for "+key, func(t *testing.T) {
			m := clone()
			delete(m, key+"_CONFIRM")
			_, _, skip, err := idpGroupGate(lookup(m))
			if err == nil || skip != "" || !strings.Contains(err.Error(), key+"_CONFIRM") {
				t.Fatalf("skip=%q err=%v, want a refusal naming %s_CONFIRM", skip, err, key)
			}
		})
		t.Run("missing value for "+key, func(t *testing.T) {
			m := clone()
			delete(m, key)
			_, _, skip, err := idpGroupGate(lookup(m))
			if err == nil || skip != "" || !strings.Contains(err.Error(), key) {
				t.Fatalf("skip=%q err=%v, want a refusal naming %s", skip, err, key)
			}
		})
	}

	t.Run("mismatched confirmation is refused", func(t *testing.T) {
		m := clone()
		m["GITHUB_ENTERPRISE_TEST_IDP_GROUP_A_CONFIRM"] = "another-group"
		_, _, skip, err := idpGroupGate(lookup(m))
		if err == nil || skip != "" {
			t.Fatalf("skip=%q err=%v, want a refusal", skip, err)
		}
	})

	t.Run("equal groups are refused", func(t *testing.T) {
		m := clone()
		m["GITHUB_ENTERPRISE_TEST_IDP_GROUP_B"] = "group-a"
		m["GITHUB_ENTERPRISE_TEST_IDP_GROUP_B_CONFIRM"] = "group-a"
		_, _, skip, err := idpGroupGate(lookup(m))
		if err == nil || skip != "" || !strings.Contains(err.Error(), "distinct") {
			t.Fatalf("skip=%q err=%v, want a refusal of equal groups", skip, err)
		}
	})
}

// The live suite refuses to manage a team whose ID already existed before
// the run; this exercises the same guard offline.
func TestIDPGroupBaselineRefusalOffline(t *testing.T) {
	baseline := map[int64]bool{42: true}
	if err := checkNewTeamID(&liveTeam{id: 42, slug: "ent:existing"}, baseline)(nil); err == nil || !strings.Contains(err.Error(), "already existed") {
		t.Fatalf("baseline ID was accepted: %v", err)
	}
	if err := checkNewTeamID(&liveTeam{id: 99, slug: "ent:new"}, baseline)(nil); err != nil {
		t.Fatalf("new ID was refused: %v", err)
	}
	if err := checkNewTeamID(&liveTeam{}, baseline)(nil); err == nil {
		t.Fatal("an unproven ID was accepted")
	}
}
