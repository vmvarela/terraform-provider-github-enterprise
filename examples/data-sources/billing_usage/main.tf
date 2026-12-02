data "github_enterprise_billing_usage" "december" {
  provider = github-enterprise

  year  = "2026"
  month = "12"
  # Omitted, the day follows GitHub's default. Set it to pin a single day.
}

# Without cost_center_id GitHub returns only usage not assigned to a cost
# center. Use "none" explicitly, or an ID, to make that choice visible.
data "github_enterprise_billing_usage" "no_cost_center" {
  provider = github-enterprise

  year           = "2026"
  month          = "12"
  cost_center_id = "none"
}
