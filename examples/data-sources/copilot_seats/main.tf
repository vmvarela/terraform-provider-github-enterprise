data "github_enterprise_copilot_seats" "openai" {
  provider     = github-enterprise
  organization = "openai"
}

resource "terraform_data" "copilot_seat" {
  for_each = {
    for seat in data.github_enterprise_copilot_seats.openai.seats :
    tostring(seat.user_id) => seat
  }

  input = {
    user_id = each.value.user_id
    login   = each.value.login
  }
}
