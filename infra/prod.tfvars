# Non-sensitive production configuration for bout.day.
# Sensitive variables (alert_email, origin_verify_secret) are supplied via TF_VAR_* secrets in GitHub Actions
# or via gitignored infra/terraform.tfvars locally.
hosted_zone_name             = "bout.day"
subdomain                    = ""
environment                  = "prod"
aws_region                   = "us-east-2"
budget_limit_usd             = "5.0"
account_budget_limit_usd     = "15.0"
disable_registration         = false
activate_cost_allocation_tag = true

# Rotate by adding a second slot, switching appsync_active_key_slot, then removing the expired slot.
appsync_active_key_slot = "primary"
appsync_public_keys = {
  primary = {
    expires = "2027-12-01T00:00:00Z"
  }
}
