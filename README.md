# Terraform Provider for GitHub Enterprise

Use Terraform or OpenTofu to manage GitHub Enterprise Cloud teams, cost centers, budgets and secret scanning custom patterns, and to read Copilot seat assignments, without taking over your repositories and organizations. Keep those in [`integrations/github`](https://registry.terraform.io/providers/integrations/github/latest/docs); use this provider for the enterprise-level gaps.

Version **0.1.0** supports enterprise teams, direct membership and organization assignments. Version **0.2.0** adds cost centers and their billing assignments. Check [releases](https://github.com/vmvarela/terraform-provider-github-enterprise/releases) for published builds. GitHub Enterprise Server is not supported.

Version **0.3.0** adds read-only SCIM user and group lookups for Enterprise Managed Users. These data sources are not available in 0.2.x; provisioning and membership stay with your identity provider (IdP).

Version **0.4.0** moves the HTTP layer onto `google/go-github` v93. It is a breaking release: the team resource and its data sources no longer expose `notification_setting`, because the library does not model it, and a SCIM attribute omitted by the IdP now reads as null or false rather than being distinguishable from an explicit empty value.

Version **0.5.0** is a breaking release for import strings: composite IDs use `:` (`my-enterprise:123456`), the separator the official `github` provider uses. Existing state keeps working, but its `id` attribute changes on the next refresh and stored import commands must be rewritten. It also lets `github_enterprise_scim_group` look a group up by `display_name` or `external_id`, failing when the name matches more than one group.

Version **0.6.0** adds `github_enterprise_budget`: a spending cap for an enterprise, organization, repository, cost center, a group of users or one user. GitHub enforces the cap server-side and destroying the resource removes it; spending already incurred is unaffected. Amounts are whole dollars, or a number of licenses for license-based products.

Version **0.6.1** adds the read-only `github_enterprise_budget` and
`github_enterprise_budgets` data sources, so budgets can be looked up and their
consumption read without being managed by Terraform. The budget login is
`username` and the list filter is `budget_scope`, the names used for the same
concepts elsewhere in this provider and in the official one.

Version **0.7.0** adds `github_enterprise_secret_scanning_custom_pattern`
(PR #62): one enterprise custom pattern for secret scanning. GitHub creates it
`unpublished`, so publish it from the enterprise secret scanning settings in the
GitHub UI, where push protection for it is also configured. Destroying it deletes
the pattern and resolves its alerts unless `post_delete_action = "delete_alerts"`
is set.

Version **0.8.0** adds the read-only `github_enterprise_billing_usage` and
`github_enterprise_billing_usage_summary` data sources (PR #67), covering the
enterprise usage and usage-summary endpoints. They are read-only and need no
write scope.

Version **0.9.0** adds `github_enterprise_cost_center_users` (PR #69), which owns
only the user assignments of one cost center, and `family_name`
(`SCIM name.familyName`) on the `scim_user` and `scim_users` data sources
(PR #68).

Version **0.10.0** adds the read-only
[`github_enterprise_copilot_seats`](docs/data-sources/copilot_seats.md) data
source. It filters enterprise seat assignments by organization; `total_seats`
counts returned assignment records, not unique enterprise billable seats. The
endpoint is in public preview and may change.

Start with the [quickstart](docs/guides/quickstart.md) if you want one page from token to a working team.

## Create a team

Use a published 0.10.x release for this example. Save it as `main.tf`, replace `my-enterprise` with your enterprise slug, and set a token as described under [Authentication](#authentication). The team starts without organization assignments:

```hcl
terraform {
  required_providers {
    github-enterprise = {
      source  = "vmvarela/github-enterprise"
      version = "~> 0.10.0"
    }
  }
}

provider "github-enterprise" {
  enterprise_slug = "my-enterprise"
}

resource "github_enterprise_team" "platform" {
  provider = github-enterprise

  name                        = "Platform"
  organization_selection_type = "disabled"
}
```

Download the provider and inspect the proposed changes before applying them:

```sh
terraform init
terraform plan
```

Use `tofu` instead of `terraform` for OpenTofu. The constraint stays within 0.10.x. Commit the lock file: it pins the exact package version and hashes Terraform selected, so a later `init` reinstalls the same bytes instead of whatever the registry serves that day, and a tampered download fails verification. See the [complete example](examples/complete) for both providers, membership and organization assignments in one configuration.

**Keep `provider = github-enterprise` on every resource and data source.** The `github_enterprise_` prefix otherwise makes Terraform select `integrations/github`, which shares that prefix.

Set `enterprise_slug` once on the provider, as above, or through `GITHUB_ENTERPRISE_SLUG`. Resources and data sources inherit it; set it on an individual block only to override that default. Changing the resolved enterprise replaces the resources bound to it; it does not move them.

## Authentication

Set `GITHUB_ENTERPRISE_TOKEN` in your shell rather than putting a token in configuration. The provider falls back to `GITHUB_TOKEN`; an explicit sensitive `token` argument overrides both. The HTTP client does not log credentials.

- **Teams:** use a classic PAT with `read:enterprise` for reads or `admin:enterprise` for writes, held by a user with the required enterprise role.
- **Direct membership:** the enterprise team members endpoints take a classic PAT with `read:enterprise` for reads and `admin:enterprise` for writes. GitHub documents them as incompatible with fine-grained PATs and GitHub App access tokens, and `admin:org` does not cover them. See [Enterprise team members](https://docs.github.com/en/enterprise-cloud@latest/rest/enterprise-teams/enterprise-team-members?apiVersion=2026-03-10).
- **Cost centers:** use a classic PAT or OAuth token with `manage_billing:enterprise`. Use an enterprise owner or billing manager: organization-owner visibility is too narrow to check billing conflicts safely.
- **Budgets:** use the same `manage_billing:enterprise` classic PAT. An organization administrator can manage organization and repository budgets; enterprise, cost-center and user scopes need an enterprise owner or billing manager. Fine-grained tokens are not supported.
- **Billing usage:** read-only. Use an enterprise owner or billing manager, an organization owner in the enterprise, or a custom role with read access to enterprise billing. App installation tokens with read enterprise billing are documented for these endpoints but not live-validated here.
- **SCIM:** requires Enterprise Managed Users. Use a setup-user classic PAT with `scim:enterprise`, or another enterprise owner's classic PAT with `admin:enterprise` for GET requests. GitHub also documents App user and installation tokens with **Enterprise SCIM: read**, not live-validated here. Fine-grained PAT support is not asserted. See [GitHub's SCIM authentication requirements](https://docs.github.com/en/enterprise-cloud@latest/rest/enterprise-admin/scim#authentication).
- **Copilot seats:** read-only. Fine-grained tokens need **Enterprise Copilot license management: read** or **Enterprise administration: read**; classic PATs need `manage_billing:copilot` or `read:enterprise`. Only enterprise owners and billing managers can view seats across child organizations and enterprise teams.
- **GitHub Apps:** supply an already-issued token; this provider does not mint or refresh it. Team resources require **Enterprise teams: read** or **write**; direct membership is not compatible with GitHub App access tokens (see **Direct membership** above). The App flow is not live-validated, and [App billing access is not generally available](https://docs.github.com/en/enterprise-cloud@latest/rest/billing/cost-centers#authentication). Permission tables alone do not prove your enterprise can grant that access.
- **Secret scanning patterns:** use a classic PAT with `admin:enterprise`, held by an enterprise owner. GitHub creates the pattern as `unpublished` and the API cannot publish it, so publish it from the enterprise secret scanning settings in the GitHub UI, where push protection for it is also configured. Destroying the resource deletes the pattern and, by default, resolves its alerts; `post_delete_action = "delete_alerts"` deletes them irreversibly instead.

Fine-grained PATs cannot call the cost-center endpoints; their compatibility with team endpoints is not asserted. The default endpoint is `https://api.github.com/`, with API version `2026-03-10`. For data residency, set `base_url` or `GITHUB_ENTERPRISE_BASE_URL` to your `https://api.YOUR-SUBDOMAIN.ghe.com/` endpoint; that path is not live-validated.

## Ownership and lifecycle

Choose a resource by what it owns, not just by its name:

| Resource | What Terraform owns |
| --- | --- |
| [`team`](docs/resources/team.md) | One enterprise team. Relationships use its stable numeric ID, not its slug. |
| [`team_membership`](docs/resources/team_membership.md) | One direct member; other members stay untouched. Let the IdP own membership of IdP-linked teams. |
| [`team_organizations`](docs/resources/team_organizations.md) | **All** organization assignments for a team in `selected` mode. Omitted organizations are removed. |
| [`cost_center`](docs/resources/cost_center.md) | The name of one cost center, not its assignments. Destroy archives it and releases its assignments; there is no hard delete. |
| [`cost_center_resources`](docs/resources/cost_center_resources.md) | **All** users, organizations, repositories and enterprise teams assigned to one cost center. Omitted categories are empty. |
| [`cost_center_users`](docs/resources/cost_center_users.md) | **Only** the users assigned to one cost center. Organizations, repositories and enterprise teams are never read or touched. |
| [`budget`](docs/resources/budget.md) | One spending cap for a scope (enterprise, organization, repository, cost center, all users or one user). Destroying it removes the cap; spending already incurred stays billed. |
| [`secret_scanning_custom_pattern`](docs/resources/secret_scanning_custom_pattern.md) | One enterprise secret scanning custom pattern. Created `unpublished`; publish it from the enterprise secret scanning settings in the GitHub UI. Destroying it deletes the pattern and resolves its alerts by default. |

**Import existing assignments before managing them. Destroying an assignment resource removes its entire current set, including additions made outside Terraform.** Use one binding per remote object, never overlapping bindings across providers or an IdP. Use the [data sources](docs/data-sources) to read existing objects without owning them.

Changing an IdP group link can replace direct membership on GitHub. That lifecycle is not live-validated; do not rely on it until you have tested it with a safe fixture.

SCIM lookups expose opaque, case-sensitive `scim_group_id` and `scim_user_id` strings. Use `scim_group_id`, **not** the data source's composite Terraform `id`, for a team's `group_id`; neither is an organization's numeric external-group ID. List lookups follow SCIM pagination and accept one API filter. They are not point-in-time snapshots: concurrent IdP changes can invalidate a listing. Names and identities read into Terraform state may contain personal information; protect that state accordingly.

Cost-center additions check other active centers and refuse known conflicts rather than silently moving billing. This requires enterprise-wide visibility and cannot prevent concurrent external changes. Partial failures retain recoverable state; inspect an unexpected reassignment before retrying. Unknown resource types stop assignment reconciliation rather than being discarded.

Supply the exact identifiers accepted by GitHub's billing API. Repository and enterprise-team identifier formats remain unverified; organization assignment, import and archival are covered by the live suite. Budgets are covered by [`budget`](docs/resources/budget.md) and the read-only [`budget`](docs/data-sources/budget.md) and [`budgets`](docs/data-sources/budgets.md) lookups, which also report the amount consumed so far. Billing usage is read-only through [`billing_usage`](docs/data-sources/billing_usage.md) and [`billing_usage_summary`](docs/data-sources/billing_usage_summary.md); the summary already filters by `organization` and `repository`, but endpoints with their own organization scope, per-user attribution and AI-specific metrics remain outside the scope.

GitHub can hide permission failures behind a 404. Check token access before accepting a plan that recreates a missing object. Explicit permission, rate-limit and server errors stop refresh without dropping state. Writes are not automatically retried: replaying an uncertain create can duplicate an object.

The [compatibility contract](docs/guides/initial-contract.md) covers incomplete API responses, group links, drift and deprecation. Its live-validated scope is enterprise teams, read-only SCIM lookups and cost centers with a classic PAT against `api.github.com`, alongside the official provider. It does not cover App tokens, IdP group lifecycle or data-residency hosts. CI exercises Terraform 1.14.3 and OpenTofu 1.11.0 on Linux, not every CLI version or target platform.

## Import and migration

Create matching configuration, then import the existing identity rather than recreating it. For a team and, from 0.2.0, a cost center's assignments:

```sh
terraform import github_enterprise_team.platform my-enterprise:123456
terraform import github_enterprise_cost_center_resources.platform my-enterprise:COST_CENTER_ID
```

Team IDs are numeric; cost-center IDs are opaque strings that survive renames. See each resource's reference for its import format. When migrating from `vmvarela/github`, import here, compare the plan, then remove the old bindings **without destroying the objects** (`removed` with `destroy = false`, or `terraform state rm` with a backup). `state replace-provider` alone cannot handle renamed types and different schemas. Do not apply while both bindings exist.

## Development

With Go 1.26.6 or newer and Terraform on `PATH` (or `TF_ACC_TERRAFORM_PATH` set), build and check the provider locally:

```sh
make check
make build
make docs
```

To use that binary, point `TF_CLI_CONFIG_FILE` at a dedicated file with your absolute `bin` path:

```hcl
provider_installation {
  dev_overrides {
    "vmvarela/github-enterprise" = "/absolute/path/to/terraform-provider-github-enterprise/bin"
  }
  direct {}
}
```

With this override, `init` still resolves the published provider; run `plan` directly once any other providers are installed. That command calls GitHub, so use an appropriate test configuration. Local HTTP tests need no credentials; real acceptance tests require explicit gates and a dedicated enterprise. See [CONTRIBUTING.md](CONTRIBUTING.md) before running them.

Packages are signed, and published versions are immutable. Use the [release verification guide](docs/guides/releases.md) to check a download; maintainers follow [RELEASING.md](RELEASING.md).

This is an independent Terraform Plugin Framework implementation, originating in [the Enterprise Teams contribution](https://github.com/integrations/terraform-provider-github/pull/3008). See [NOTICE](NOTICE) and [LICENSE](LICENSE) for attribution and terms.
