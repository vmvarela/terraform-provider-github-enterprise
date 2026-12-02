# Manages ONLY the user assignments of the cost center. Organizations,
# repositories and enterprise teams are never read, written or removed here.
resource "github_enterprise_cost_center_users" "example" {
  provider = github-enterprise

  cost_center_id = "cc-example"

  users = ["octocat"]
}
