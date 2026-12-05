# Cost Explorer tag activation is account-wide in us-east-1; manage only from prod to avoid multi-env state conflicts.
# AWS Cost Explorer takes up to 24h after first resource tagging to discover a new tag key.
resource "aws_ce_cost_allocation_tag" "project" {
  count    = var.environment == "prod" && var.activate_cost_allocation_tag ? 1 : 0
  provider = aws.us_east_1
  tag_key  = "Project"
  status   = "Active"
}

resource "aws_budgets_budget" "jamline_monthly" {
  name         = "${local.name_prefix}-monthly-cap"
  budget_type  = "COST"
  limit_amount = var.budget_limit_usd
  limit_unit   = "USD"
  time_unit    = "MONTHLY"

  cost_filter {
    name   = "TagKeyValue"
    values = ["user:Project$JamLine"]
  }

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 80
    threshold_type             = "PERCENTAGE"
    notification_type          = "ACTUAL"
    subscriber_email_addresses = [var.alert_email]
  }

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 100
    threshold_type             = "PERCENTAGE"
    notification_type          = "FORECASTED"
    subscriber_email_addresses = [var.alert_email]
  }
}

# Unfiltered account-wide safety net catches Route 53 domain renewal, DNS queries, and untagged or pre-activation costs.
resource "aws_budgets_budget" "account_total_monthly" {
  name         = "${local.name_prefix}-account-monthly-cap"
  budget_type  = "COST"
  limit_amount = var.account_budget_limit_usd
  limit_unit   = "USD"
  time_unit    = "MONTHLY"

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 80
    threshold_type             = "PERCENTAGE"
    notification_type          = "ACTUAL"
    subscriber_email_addresses = [var.alert_email]
  }

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 100
    threshold_type             = "PERCENTAGE"
    notification_type          = "FORECASTED"
    subscriber_email_addresses = [var.alert_email]
  }
}
