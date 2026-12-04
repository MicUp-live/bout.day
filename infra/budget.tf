resource "aws_budgets_budget" "jamline_monthly" {
  name         = "jamline-monthly-cap"
  budget_type  = "COST"
  limit_amount = var.budget_limit_usd
  limit_unit   = "USD"
  time_unit    = "MONTHLY"

  cost_filter {
    name   = "TagKeyValue"
    values = ["user:service$jamline"]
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

resource "aws_sqs_queue" "statsbook_dlq" {
  name                      = "jamline-statsbook-exports-dlq"
  message_retention_seconds = 1209600
}

# Visibility is six times the worker timeout, per AWS guidance for Lambda SQS event sources, so retries never overlap a running export.
resource "aws_sqs_queue" "statsbook" {
  name                       = "jamline-statsbook-exports"
  visibility_timeout_seconds = 360

  redrive_policy = jsonencode({
    deadLetterTargetArn = aws_sqs_queue.statsbook_dlq.arn
    maxReceiveCount     = 3
  })
}
