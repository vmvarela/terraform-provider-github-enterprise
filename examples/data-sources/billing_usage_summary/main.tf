data "github_enterprise_billing_usage_summary" "actions" {
  provider = github-enterprise

  year    = "2026"
  month   = "12"
  product = "Actions"
}
