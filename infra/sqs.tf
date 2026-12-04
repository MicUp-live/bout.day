resource "aws_sqs_queue" "statsbook_dlq" {
  name                      = "${local.name_prefix}-statsbook-exports-dlq"
  message_retention_seconds = 1209600
  sqs_managed_sse_enabled   = true
}

# Visibility is six times the worker timeout, per AWS guidance for Lambda SQS event sources, so retries never overlap a running export.
resource "aws_sqs_queue" "statsbook" {
  name                       = "${local.name_prefix}-statsbook-exports"
  visibility_timeout_seconds = 360
  sqs_managed_sse_enabled    = true

  redrive_policy = jsonencode({
    deadLetterTargetArn = aws_sqs_queue.statsbook_dlq.arn
    maxReceiveCount     = 3
  })
}
