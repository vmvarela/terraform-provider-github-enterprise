---
page_title: "Quickstart"
description: |-
  Create an enterprise team, with a direct member or an IdP-linked group, and assign organizations in a few minutes.
---

# Quickstart

This provider manages GitHub Enterprise Cloud objects that `integrations/github`
does not: enterprise teams, their members and organization assignments, read-only
SCIM and Copilot seat lookups, cost centers and billing budgets. Both providers
can live in the same configuration.

## 1. Authenticate

Use a classic personal access token from an enterprise owner, exported rather than
written into configuration:

```sh
export GITHUB_ENTERPRISE_TOKEN=ghp_...
export GITHUB_ENTERPRISE_SLUG=my-enterprise
```

Teams and direct membership use a classic PAT with `read:enterprise` for reads and
`admin:enterprise` for writes. For direct membership GitHub documents the
enterprise team members endpoints as incompatible with fine-grained PATs and
GitHub App access tokens, and `admin:org` does not cover them. Cost centers and
budgets need `manage_billing:enterprise` and an enterprise owner or billing manager;
organization and repository budgets also accept an organization administrator.
Fine-grained tokens cannot call these endpoints.

## 2. Configure the provider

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
  # Optional: both values fall back to the environment variables above.
  enterprise_slug = "my-enterprise"
}
```

The official provider also declares `github_*` types, so **every resource and data
source states `provider = github-enterprise`**. Forgetting it is the most common
first error: Terraform reports that provider `github` does not support the type.

## 3. Create a team

Pick **one** of the two routes below. They are alternatives for the same
`github_enterprise_team.platform` block, not steps to run in sequence: route B
replaces the route A block, so never apply one on top of the other, and never
declare the team twice.

### Route A: a direct member

```hcl
resource "github_enterprise_team" "platform" {
  provider = github-enterprise

  name                        = "Platform"
  description                 = "Platform Engineering"
  organization_selection_type = "selected"
}

resource "github_enterprise_team_membership" "ana" {
  provider = github-enterprise

  team_id  = github_enterprise_team.platform.team_id
  username = "ana"
}
```

`team_id` is the numeric ID and stays the same across renames, so reference it
instead of the slug. `organization_selection_type = "selected"` is what allows the
next step; leave it out and the team keeps no organization access.

### Route B: an IdP-linked group

For a team your identity provider provisions, link the group instead of adding a
direct member. This replaces the whole route A block — same alias, no membership
resource:

```hcl
data "github_enterprise_scim_group" "platform" {
  provider = github-enterprise

  display_name = "Platform"
}

resource "github_enterprise_team" "platform" {
  provider = github-enterprise

  name                        = "Platform"
  description                 = "Platform Engineering"
  group_id                    = data.github_enterprise_scim_group.platform.scim_group_id
  organization_selection_type = "selected"
}
```

The lookup is keyed on `display_name` and fails when it matches zero or several
groups, so an ambiguous name never silently picks a group: use `scim_group_id`
with the exact ID instead when more than one group is called `Platform`.

A team linked to an IdP group is provisioned by the IdP: manage its memberships
there, not with `github_enterprise_team_membership`. Linking can replace direct
membership on GitHub, and that lifecycle is not live-validated; test it with a
safe fixture before relying on it. Setting `group_id = ""` unlinks the group.

## 4. Assign organizations

Both routes reach this step unchanged:

```hcl
resource "github_enterprise_team_organizations" "platform" {
  provider = github-enterprise

  team_id            = github_enterprise_team.platform.team_id
  organization_slugs = ["platform-org", "tools-org"]
}
```

This resource is authoritative: an organization missing from the list is removed.
Keep one instance per team, and import existing assignments before the first apply.

## 5. Read what already exists

```hcl
data "github_enterprise_team" "platform" {
  provider = github-enterprise

  slug = "platform"
}
```

Data sources never truncate a list; they page through every result. A single lookup
that returns 404 fails the plan instead of reporting an empty object.

## Import instead of recreating

```sh
terraform import github_enterprise_team.platform my-enterprise:123456
terraform import github_enterprise_team_membership.ana my-enterprise:123456:ana
terraform import github_enterprise_team_organizations.platform my-enterprise:123456
terraform import github_enterprise_cost_center.infra my-enterprise:<cost-center-id>
```

Route A additionally imports the direct member
(`github_enterprise_team_membership.ana`); route B has no membership resource to
import, because the IdP owns membership. The team, organization and cost-center
imports are the same for both routes.

Every ID is `<enterprise_slug>:<object>`, the same separator the official `github`
provider uses. Sharing the separator does not make an ID importable into another
provider's resource on its own: import with configuration that matches the
existing object, then review the plan before applying.

## When something fails

- **HTTP 404** means the object is missing *or* the token cannot see it. GitHub hides
  permission failures this way, so check the token scopes and the enterprise role
  before assuming the object is gone.
- **HTTP 403** usually means a missing enterprise scope or an account that is not an
  enterprise owner.
- **"provider github does not support resource type"** means the block is missing
  `provider = github-enterprise`.
- **A plan that wants to remove organizations** means another instance manages the
  same team's assignments, or the import did not run.

Diagnostics never include response bodies or headers, so a token cannot leak through
an error message.

See the [compatibility contract](initial-contract.md) for ownership rules, drift
handling and API limitations.
