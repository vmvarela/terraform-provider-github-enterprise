---
page_title: "Compatibility and lifecycle"
description: |-
  Ownership, drift behaviour, import requirements and compatibility commitments for the published release line.
---

# Compatibility and lifecycle

This page defines what each resource owns, how the provider behaves when GitHub
returns incomplete data, and which compatibility commitments apply to the
published release line, from the first 0.1.0 build through the current 0.10.x
family. Release mechanics are covered by the
[release verification guide](https://github.com/vmvarela/terraform-provider-github-enterprise/blob/master/docs/guides/releases.md).

The provider complements `integrations/github` with enterprise teams, cost centers,
billing budgets, Copilot seat assignments and secret scanning custom patterns
missing from the official provider. Its source is `vmvarela/github-enterprise`, its
local name is `github-enterprise`, and resource and data source types start with
`github_enterprise_`. The prefix is shared with some official resources: every
resource and data source must explicitly select `provider = github-enterprise`, or
Terraform infers the official provider from the type name.

## Scope and ownership

| Resource | Ownership | Import ID |
| --- | --- | --- |
| `github_enterprise_team` | One enterprise team | `enterprise_slug:team_id` |
| `github_enterprise_team_membership` | One direct member; other members are untouched | `enterprise_slug:team_id:username` |
| `github_enterprise_team_organizations` | The complete organization assignment set | `enterprise_slug:team_id` |
| `github_enterprise_cost_center` (from v0.2.0) | One cost center; destroy archives it | `enterprise_slug:cost_center_id` |
| `github_enterprise_cost_center_resources` (from v0.2.0) | The complete cost-center assignment set across all supported categories | `enterprise_slug:cost_center_id` |
| `github_enterprise_cost_center_users` | Only the user assignments of one cost center; organizations, repositories and teams are never read or touched | `enterprise_slug:cost_center_id` |
| `github_enterprise_budget` (from v0.6.0) | One spending budget; destroy removes the cap, and spend already incurred stays billed | `enterprise_slug:budget_id` |
| `github_enterprise_secret_scanning_custom_pattern` | One enterprise secret scanning custom pattern; destroy deletes it and resolves its alerts by default | `enterprise_slug:pattern_id` |

To move an existing cost center from `cost_center_resources` to
`cost_center_users`, import the users first, then remove the full-set resource
from state and configuration. Destroying `cost_center_resources` deletes every
assignment category of the cost center, including organizations, repositories
and teams.

Read-only data sources are `github_enterprise_team`, `github_enterprise_teams`,
`github_enterprise_team_membership`, `github_enterprise_team_organizations`,
`github_enterprise_cost_center`, `github_enterprise_cost_centers`,
`github_enterprise_budget`, `github_enterprise_budgets`,
`github_enterprise_billing_usage`, `github_enterprise_billing_usage_summary`,
`github_enterprise_scim_group`, `github_enterprise_scim_groups`,
`github_enterprise_scim_user`, `github_enterprise_scim_users` and
`github_enterprise_copilot_seats` (from v0.10.0): fifteen in
total, matching the provider's `DataSources()` registry. A missing single team,
membership, SCIM group or SCIM user is an error; list lookups may return empty
collections. An existing membership reports `is_member = true`.

## Copilot seat assignments (v0.10.0)

The `github_enterprise_copilot_seats` data source reads enterprise seat
assignments and returns records associated with the requested organization.
Enterprise-team assignments without an organization are omitted, and results
are sorted by stable `user_id`. Its `total_seats` counts the returned
organization assignment records, not GitHub's enterprise-wide unique billable
seats. This read-only endpoint is in public preview and may change.

Secret scanning custom patterns are created `unpublished`: the API cannot
publish them, so publish the pattern from the enterprise secret scanning
settings in the GitHub UI, where push protection for it is also configured.
`name` is immutable upstream, so changing it replaces the resource. Destroying
it deletes the pattern and resolves its alerts unless
`post_delete_action = "delete_alerts"` is set, which deletes them
irreversibly. The endpoints require a token with `admin:enterprise`.

## Identity and drift

Team relationships use positive numeric team IDs, never slugs. Slugs may change during
renames and may be reused by another team. A failed slug lookup after a positive
ID match is inconclusive: retry the operation, retaining the existing state.
GitHub can mask authorization failures as 404, so verify token access before
applying a plan that proposes recreating missing resources.

Team creation defaults to `organization_selection_type = "disabled"`. This is a
request default, not a substitute for a missing remote value. Refresh and import
fail without changing state if GitHub omits `organization_selection_type`. Data
sources expose an omitted mode as `null`.

The provider does not manage `notification_setting`: go-github v93 does not model
it, so it cannot be read back or drift-checked. Assignment creation and updates require an observed `selected` mode,
because `selected` cannot be verified otherwise.

Removing a description clears it. An empty `group_id` unlinks the IdP group using
an explicit JSON null. Unrelated updates do not resend `group_id`. Direct members
must not be managed by Terraform while the IdP owns the team's membership, and
changing a group link may replace direct membership on GitHub.

Only one assignment resource may own a team. Import existing assignments before
managing them. Omitted organizations are removed; an empty set removes all.
Destroy removes all current assignments, including changes made outside Terraform.
Partial failures retain observed assignments so a later plan can reconcile them.

### Cost centers from v0.2.0

Cost centers are available from v0.2.0, not in v0.1.0. They have opaque string IDs,
not numeric team IDs. Renaming preserves identity; archiving is not a hard delete.
Refresh treats an explicitly deleted cost center as absent. The single/list
`github_enterprise_cost_center` and `github_enterprise_cost_centers` data sources
expose the API's raw resource types and names.

The cost-center resource manages its name only. One `cost_center_resources`
resource owns all four assignment categories: `users`, `organizations`,
`repositories` and `enterprise_teams`. Omitted categories are empty. Import
existing assignments first; destroy removes every current assignment, including
out-of-band additions. Unknown resource types prevent reconciliation rather than
being silently ignored. Do not create overlapping Terraform bindings.

Adding a resource can move its billing from another cost center. The provider
checks other active centers before additions and rejects observed conflicts.
Use an enterprise owner or billing manager with visibility of the whole
enterprise; limited organization-owner visibility cannot establish exclusivity.
Concurrent external changes are not atomic with this check. Unexpected
reassignments and partial failures require inspection, not blind retries.

Supply exact billing API resource identifiers. The public API does not fully
specify repository and enterprise-team formats, and their live behavior has not
been verified. Billing usage is read-only through two data sources; premium
requests, AI credits and organization- or user-level usage are not managed.

Cost centers and budgets require a classic PAT or OAuth access token with
`manage_billing:enterprise`. Budgets also accept an organization administrator token
for organization and repository scopes. Fine-grained PATs cannot call these endpoints.
GitHub App billing authentication is not generally available: generated
permission tables do not prove that the enterprise can grant Enterprise billing
permission. Verify availability and the required operations before using an App.
See the [API authentication notice](https://docs.github.com/en/enterprise-cloud@latest/rest/billing/cost-centers#authentication).

Read-only usage data sources accept an enterprise owner or billing manager, an organization owner in the enterprise, or a custom role with read access to enterprise billing. GitHub documents installation tokens with read enterprise billing for those endpoints; that flow is not live-validated here.

## Read-only SCIM lookups (v0.3)

The `scim_group`, `scim_groups`, `scim_user` and `scim_users` data sources read
existing identities in an Enterprise Managed Users enterprise. They do not
provision users or groups or manage membership; the IdP remains the only SCIM
writer. They are available from v0.3.0 and not in 0.2.x builds.

SCIM IDs are opaque, case-sensitive strings, distinct from IdP `external_id`
values and numeric GitHub IDs. Use a group's `scim_group_id` for a team's
`group_id`, not its composite Terraform `id`. Empty optional properties read as
null; an inactive user reads `active = false`, and an omitted `active` is
indistinguishable from an explicit false because the library types it as a plain
boolean. User lists include soft-deprovisioned users but not permanently deleted
identities.

Look up an existing IdP group by its GitHub-issued
SCIM ID and use that raw identity when linking a team:

```hcl
data "github_enterprise_scim_group" "platform" {
  provider      = github-enterprise
  scim_group_id = var.scim_group_id
}

resource "github_enterprise_team" "platform" {
  provider = github-enterprise
  name     = "Platform"
  group_id = data.github_enterprise_scim_group.platform.scim_group_id
}
```

Set `enterprise_slug` on the provider. Linking can replace direct membership;
do not also manage it with `team_membership`. Do not substitute an empty group ID
when a lookup fails: an empty `group_id` unlinks the team.

List filters are passed to GitHub unchanged. Groups support `externalId`, `id`
and `displayName`; users additionally support `userName`, which is not necessarily
the normalized GitHub login. GitHub supports one filter, not multiple filters.
SCIM pagination follows `startIndex` and `count`, not REST page links. Empty
matches return an empty list; a missing single object or an incomplete/malformed
response produces an error. Offset pagination is not a snapshot of concurrent
IdP changes. Protect Terraform state containing identity information.

Use a setup-user classic PAT with `scim:enterprise`, or another enterprise owner's
classic PAT with `admin:enterprise` for reads. Read-only lookups were validated live
on `api.github.com` with a classic PAT on 2026-10-30. GitHub also documents App user
and installation tokens with **Enterprise SCIM: read**; that flow is not
live-validated here. Fine-grained PAT support is not asserted. See
[SCIM authentication](https://docs.github.com/en/enterprise-cloud@latest/rest/enterprise-admin/scim#authentication).
SCIM uses `https://api.github.com/` or the configured
`https://api.SUBDOMAIN.ghe.com/` root. Data-residency hosts, multi-page pagination
and concurrent IdP changes remain unvalidated by this provider.

## Compatibility

The provider targets GitHub Enterprise Cloud; the SCIM data sources additionally
require Enterprise Managed Users. No GitHub Enterprise Server support is claimed.
Read-only billing usage data sources cover the enterprise usage and usage-summary
endpoints; the summary already filters by `organization` and `repository`, but
endpoints with their own organization scope, per-user attribution and
AI-specific metrics remain outside its scope. The default API version is
`2026-03-10`.

Packages are built for Linux, macOS and Windows on amd64 and arm64. Releases are
validated with Terraform 1.14.3 and OpenTofu 1.11.0 on Linux; cross-compilation
does not establish runtime acceptance on the other platforms.

Team authentication verified against `api.github.com` uses a classic PAT, with
`read:enterprise` for reads and `admin:enterprise` for writes. An already-issued
GitHub App token with **Enterprise teams: read** or **write** is accepted for team
resources, but minting and refreshing installation tokens are the caller's
responsibility and the App-token flow has not been validated live. Direct
membership of an enterprise team is a different endpoint group: GitHub documents
it as incompatible with fine-grained PATs and GitHub App access tokens, so only
the classic PAT scopes above apply there. Fine-grained PAT compatibility is not
asserted elsewhere. Data-residency hosts are supported through `base_url` or
`GITHUB_ENTERPRISE_BASE_URL` but have not been exercised against a live enterprise.

Coexistence with `integrations/github` 6.13.0 was verified against a test
enterprise: the [complete
example](https://github.com/vmvarela/terraform-provider-github-enterprise/tree/master/examples/complete)
planned, applied and destroyed a team, its direct membership and one organization
assignment while the official provider read the enterprise account, leaving no
residue. Import creates a binding; it does not transfer ownership from another
provider. Never apply two bindings that manage the same remote object.

## Deprecation and removal

This provider fills gaps in the official `github` provider, and both are meant to
be installed side by side. Because both declare `github_*` type names, a type that
exists in both is ambiguous and breaks the pair. So when the official provider
releases an equivalent resource or data source, this provider removes its own in
the next minor release rather than keeping a deprecated copy.

The release notes for that version name the minimum official version, compare
schemas and ownership, and give the import that moves state without deleting
remote objects. Do not assume `state replace-provider` is sufficient across
different schemas. Before 1.0, removal happens in a minor release; after 1.0 it
requires a major version.

Within v0.1.x the provider preserves resource names, attribute meanings, defaults,
ownership and import formats. Any necessary incompatible correction requires a
documented migration and a new minor version.
