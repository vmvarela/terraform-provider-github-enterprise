# Contributing

Keep this provider focused on enterprise-level capabilities missing from
`integrations/github`. Reproduce a lifecycle or API behavior issue before changing
it.

## Before opening a pull request

`master` is protected: every change lands through a pull request, and the
`test`, `opentofu`, `package` and `gosec` checks must pass before it can merge.
The branch ruleset requires exactly those four status checks on `master`
(observed 2026-12-07): `test`, `opentofu` and `package` come from `ci.yml`,
`gosec` from the `Security` workflow. Enable auto-merge and the pull request
merges itself when the checks are green; direct pushes are rejected.

Run `make check` and `make integration`; they are separate gates and neither
implies the other. `make check` verifies formatting, runs `go vet` and the
whole test suite with the race detector; the CLI-backed tests inside it are
skipped when no Terraform binary is available (or `TF_ACC_TERRAFORM_PATH` is
unset). Set `TF_REQUIRE_CLI=1` — as the CI workflow environment does — to turn
that skip into a failure, so a local `make check` cannot silently omit the CLI
coverage CI performed. `make integration` always requires the CLI and runs only
the `TestTerraform*` suite against the HTTP fixture. Both stay offline:
HTTP-backed Terraform integration tests must not require real credentials. Add
meaningful regression coverage for changes to identity, import, pagination,
drift, and destructive operations. Use a dedicated enterprise for real
acceptance tests, which are always opt-in.

## Design constraints

Use numeric team identities in relationships. Never trust a slug as immutable
identity. Do not silently turn API permission failures into missing resources.
Preserve recoverable state after partially applied assignment updates. Avoid
automatic retries of non-idempotent operations.

Keep schemas, examples and Registry documentation consistent. Document ownership
(individual or authoritative), import syntax, token permissions and compatibility
limits. Do not add resources for reporting alone without a concrete Terraform use
case.

The provider name is `github-enterprise`; resource and data source types start with
`github_enterprise_`. Examples must explicitly set `provider = github-enterprise` so
they work alongside the official `github` provider. Run `make docs` after changing
schemas or examples.

`docs/` is published to the Terraform and OpenTofu registries as-is, so it
describes the provider to its users and never the process of building or releasing
it. CI graphs, package recipes, signing-key custody, registry registration and
acceptance-test plumbing belong in `RELEASING.md` or here.

Use conventional commit titles (`feat:`, `fix:`, `docs:`, `test:`, `ci:`). Releases
are manual version tags; merging a pull request does not publish a release. See
[RELEASING.md](RELEASING.md) for the release procedure and
[the compatibility contract](docs/guides/initial-contract.md) for the commitments
each release must keep.

## Static security analysis

The separate `Security` workflow runs gosec v2.30.0 on pushes to `master` and
pull requests, and uploads SARIF to GitHub code scanning. It retains the existing
CI jobs and required check names. gosec is Apache-2.0 licensed and runs
without an account, paid service or AI autofix; code scanning is free for this
public repository.

The scan covers production Go packages, not test files. It complements `go vet`
with security rules and data-flow checks; it does not validate Terraform
ownership semantics, live permissions or known dependency vulnerabilities.

Review findings in **Security → Code scanning**, filtered by gosec. Fix real
issues and explain any false-positive dismissal. If an inline suppression is
necessary, scope `#nosec` to the specific rule and include a justification.
Do not disable entire rule groups merely to make the check green.

Findings fail the new job, but the SARIF upload still runs so they remain
reviewable. Processing and upload errors also fail the job; a missing analysis
is not a clean result. The `Security` workflow is what produces the `gosec`
status check that the `master` branch ruleset requires (observed 2026-12-07),
so this workflow must stay green for pull requests to merge. A release that
reuses the CI workflow runs only the `ci.yml` jobs (`test`, `opentofu`,
`package`), not gosec.

## Live acceptance tests

Live tests are opt-in and fail closed; pull-request CI never runs them. All suites
except `TestAccSCIM` and `TestAccCopilotSeatsDataSource` write to a real
enterprise. Gate every invocation per command, with the confirmation in the same
shell and never recorded in `.envrc` or shell profiles:

```sh
TF_ACC=1 GITHUB_ENTERPRISE_SLUG=my-test-enterprise \
  GITHUB_ENTERPRISE_TEST_CONFIRM=my-test-enterprise \
  go test ./internal/provider -run '^TestAccTeam$' -v
```

- `TF_ACC` must be exactly `1`; any other value (including `0`) skips the tests.
- `GITHUB_ENTERPRISE_TEST_CONFIRM` must exactly match `GITHUB_ENTERPRISE_SLUG`,
  naming the intended enterprise in the same command.
- The configured `GITHUB_ENTERPRISE_BASE_URL` must be GitHub Enterprise Cloud
  (`api.github.com` or `*.ghe.com`); loopback and other hosts are refused before
  any request.

Suites and required fixtures:

- `TestAccSCIM` is read-only: additionally requires existing
  `GITHUB_ENTERPRISE_TEST_SCIM_GROUP_ID` and
  `GITHUB_ENTERPRISE_TEST_SCIM_USER_ID`, each repeated exactly in its matching
  `_CONFIRM` variable. Use approved fixtures in a dedicated Enterprise Managed
  Users enterprise. It reads each object and lists using an exact ID filter;
  it does not provision identities, change membership, link teams or run teardown.
  SCIM credentials differ from team credentials: see [Authentication](README.md#authentication).
  This suite passed read-only live on 2026-10-30; see the live evidence below.
- `TestAccCopilotSeatsDataSource` is read-only and plan-only. It additionally
  requires `GITHUB_ENTERPRISE_TEST_COPILOT_ORGANIZATION=<slug>` and
  `GITHUB_ENTERPRISE_TEST_COPILOT_ORGANIZATION_CONFIRM` to match in the same
  command, using an approved fixture.
  It checks that the aggregate seat count is available and performs no writes or
  teardown. Plans can contain personal seat details; do not persist or log them.
  This suite passed read-only on 2026-12-14 against GitHub Enterprise Cloud;
  sensitive fixture values and seat data are not recorded here.
- `TestAccTeam` (core): creates a uniquely named `tf-acc-*` team, reads it through
  both team data sources, reconciles an out-of-band rename back to the configured
  name, renames it, clears its description, imports it and verifies the numeric ID
  stays stable. No `group_id` is involved.
- `TestAccTeamMembership`: additionally requires
  `GITHUB_ENTERPRISE_TEST_USERNAME=<user>` plus
  `GITHUB_ENTERPRISE_TEST_USER_CONFIRM` set to exactly that username, confirming
  the user is a disposable, approved fixture. The team is created and verified
  against the baseline before the membership is written; an out-of-band removal of
  that membership is reconciled. Adds, reads, imports and removes the membership on
  the test-created team only.
- `TestAccTeamOrganizations`: additionally requires
  `GITHUB_ENTERPRISE_TEST_ORG_A=<slug>`, `GITHUB_ENTERPRISE_TEST_ORG_B=<slug>`
  (distinct) plus `GITHUB_ENTERPRISE_TEST_ORGS_CONFIRM` set to exactly
  `<ORG_A>,<ORG_B>`, confirming both are dedicated test organizations. Exercises
  assignment drift reconciliation, authoritative set removal (`[A,B]` → `[A]`), the
  empty set and resource deletion on the test-created team only.
- `TestAccTeamGroupLink`: additionally requires
  `GITHUB_ENTERPRISE_TEST_IDP_GROUP_A=<scim-group-id>`,
  `GITHUB_ENTERPRISE_TEST_IDP_GROUP_B=<scim-group-id>` (distinct) and
  `GITHUB_ENTERPRISE_TEST_IDP_USER=<username>`, each repeated exactly in its
  matching `_CONFIRM` variable (`GITHUB_ENTERPRISE_TEST_IDP_*_CONFIRM`) in the
  same command; empty, equal or unconfirmed fixtures are refused before any
  request. Verifies both IdP groups by SCIM read first, captures the team
  baseline before creation, accepts only a new positive ID absent from that
  baseline, resolves the team by identity before every update and teardown,
  and adds an approved direct member to the test-created team before any
  link. It then links group A, applies an innocuous update, switches to group
  B and unlinks with `group_id = ""`, reading the team after each transition
  and logging whether the direct member is present, absent or inconclusive —
  an observation for the live record, never an assertion about GitHub's
  semantics. **Status: prepared but never executed against a real enterprise;
  no live result is recorded for this suite.**
- `TestAccCostCenter`: creates a uniquely named cost center, reads both cost-center
  data sources, renames it, imports it and checks its stable opaque ID. Destroy
  archives it; **each run leaves an archived record**, not a hard-deleted object.
- `TestAccBudget`: requires `GITHUB_ENTERPRISE_TEST_ORG_A=<login>` plus
  `GITHUB_ENTERPRISE_TEST_BUDGET_CONFIRM` set to exactly that login in the same
  command. Creates an organization-scoped budget with a harmless amount and
  `prevent_further_usage = false`, updates the amount, imports it and deletes it.
  Nothing pre-existing is adopted or edited.
- `TestAccSecretScanningCustomPattern`: additionally requires
  `GITHUB_ENTERPRISE_TEST_SECRET_SCANNING_CONFIRM` set to exactly
  `GITHUB_ENTERPRISE_SLUG` in the same command. Creates a uniquely named pattern
  with an innocuous regex, reads it back, changes the regex, imports it and
  destroys it, verifying by API that the exact pattern ID is gone. Requires an
  enterprise owner token with `admin:enterprise`. Nothing pre-existing is
  adopted, edited or deleted.
- `TestAccCostCenterResources`: additionally requires at least one disposable,
  initially unassigned billing fixture. Set any of
  `GITHUB_ENTERPRISE_TEST_CC_USER`, `GITHUB_ENTERPRISE_TEST_CC_ORG`,
  `GITHUB_ENTERPRISE_TEST_CC_REPO` or `GITHUB_ENTERPRISE_TEST_CC_TEAM`, with each
  supplied value repeated exactly in its matching `_CONFIRM` variable in the same
  command. Values must be the exact identifiers the billing API accepts; repository
  and enterprise-team formats remain unverified. The suite creates and verifies a
  new cost center before assigning fixtures, imports the assignment set, empties it
  and archives the test-created center. This changes real billing attribution:
  never use production users, organizations, repositories or teams as fixtures.

Cost-center suites require enterprise-wide billing visibility: use a classic PAT
with `manage_billing:enterprise` held by an enterprise owner or billing manager.
Organization-owner tokens cannot establish cross-center exclusivity. GitHub App
Enterprise billing permission is not generally available; verify that the target
enterprise can grant it and that the required operations work before using an App
token. Fine-grained PATs cannot call these endpoints. Both cost-center suites
passed live on 2026-10-30 with a classic PAT; the assignment suite used a
dedicated test organization, because the user fixture was already assigned to an
active cost center and the preflight correctly refused it.

For cost centers, capture the baseline of both active and deleted IDs before
creation and accept only a newly returned ID absent from it. Verify that exact ID
is archived and empty afterward; a test-only provider guard refuses to archive
baseline or empty IDs even during automatic teardown. Never adopt or clean up by
name. Preflight refuses
already-assigned fixtures but is not atomic with concurrent external writes. If a
run fails or is interrupted, inspect its exact ID, state and assignments manually;
do not rerun blindly or sweep unrelated cost centers.

Safety model: a read-only listing of existing team IDs is captured before creation,
and only a team whose numeric ID is absent from that baseline is accepted; destroy
verification checks that exact ID is gone. Teams are never adopted or deleted by
name, and import steps use only IDs from the same test's state. There is no
sweeper: if the test process is killed during a network-ambiguous step, the team can
remain — inspect the enterprise and resolve it manually rather than guessing.

All three team suites passed against `api.github.com` on 2026-10-19 using a classic PAT
and API version `2026-03-10`. `TestAccSCIM` passed read-only against `api.github.com`
on 2026-10-30 using a classic PAT, exercising single-object lookups and `id eq` filtered
lists only. `TestAccSCIM` passed read-only again on 2026-12-02, and a local Terraform
run with a development override read `family_name` from a real SCIM `name.familyName`
with nothing created or changed. Both cost-center suites passed against `api.github.com` on 2026-10-30 using
a classic PAT: create, read, rename, import, resource assignment and archival on the
test-created center. Live coexistence with `integrations/github` 6.13.0 was verified on 2026-10-23
through `examples/complete`. The budget data sources were exercised read-only against
`api.github.com` on 2026-10-31 through a local Terraform run with a development
override: the list followed every page, the `scope` filter narrowed the result and the
single-object lookup read one budget by ID, with nothing created or changed. GitHub App
tokens, fine-grained PATs, IdP group lifecycle, multi-page SCIM pagination, concurrent
IdP changes and data-residency hosts remain unverified; record a new result here when
one of them is exercised. The `TestAccBudget` and `TestAccSecretScanningCustomPattern`
acceptance suites have no recorded live run as of 2026-12-07: the read-only budget
data-source exercise above does not validate budget writes, and no secret-scanning
pattern lifecycle has been observed. Annotate a date and scope here only for a run
that actually happened.

## Overlap with the official provider

Check released functionality and lifecycle semantics upstream, not just an open
pull request or a matching name. Stop adding overlapping features once
`integrations/github` provides an equivalent, and remove ours instead of
maintaining two implementations.

Use the upstream names. When an open pull request in `integrations/github`
already names the resource or data source, adopt that exact name here, so that
removing ours later is a provider swap and not a configuration rewrite.

Removal, not deprecation-in-place, is the rule: both providers declare `github_*`
type names, so the same type in both makes the pair unusable — Terraform cannot
tell which provider owns `github_enterprise_ruleset`. The first minor release after
the official equivalent ships drops our resource or data source, and its release
notes name the minimum official version and the import path that avoids deleting
remote objects. See the [compatibility contract](docs/guides/initial-contract.md).

`terraform init` does not catch this: Terraform has no cross-provider type
registry, so a duplicated type silently binds to the provider whose local name
matches the prefix. Two scripts track the gap instead, and the `Upstream`
workflow runs both weekly and on demand:

- `make upstream-check` compares the types this provider declares with the
  official provider's published schema and fails on any collision. Release
  notes must not ship a release that fails it.
- `make upstream-prs-check` compares the types proposed by the official
  provider's open pull requests with a recorded baseline
  (`scripts/upstream-prs.txt`). It fails when a type appeared, moved to another
  pull request or disappeared since the baseline, which covers both a new pull
  request and a rename before merge. It also prints the proposed types this
  provider already declares: a standing risk, since those names can still
  change, but not a failure while the baseline records them. After reviewing the
  report, `make upstream-prs-baseline` accepts the current state.
- `make go-github-check` reports a newer go-github, builds and tests the
  provider against the newest patch of the pinned major, lists the enterprise
  SDK methods added since the pinned version, and prints the enterprise methods
  this provider still does not call. A new major or a build failure fails the
  job; new methods and unused methods are the backlog to turn into issues.
