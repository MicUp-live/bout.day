locals {
  api_zip    = "${path.module}/../bin/api.zip"
  worker_zip = "${path.module}/../bin/worker.zip"
}

data "aws_iam_policy_document" "lambda_assume" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }
  }
}

resource "aws_cloudwatch_log_group" "api" {
  name              = "/aws/lambda/${local.name_prefix}-api"
  retention_in_days = 14
}

resource "aws_cloudwatch_log_group" "worker" {
  name              = "/aws/lambda/${local.name_prefix}-statsbook-worker"
  retention_in_days = 14
}

resource "aws_iam_role" "api" {
  name               = "${local.name_prefix}-api"
  assume_role_policy = data.aws_iam_policy_document.lambda_assume.json
}

resource "aws_iam_role" "worker" {
  name               = "${local.name_prefix}-statsbook-worker"
  assume_role_policy = data.aws_iam_policy_document.lambda_assume.json
}

data "aws_iam_policy_document" "api" {
  statement {
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${aws_cloudwatch_log_group.api.arn}:*"]
  }
  statement {
    actions   = ["dsql:DbConnect"]
    resources = [aws_dsql_cluster.jamline.arn]
  }
  statement {
    actions   = ["appsync:EventPublish"]
    resources = [aws_appsync_channel_namespace.bouts.channel_namespace_arn]
  }
  statement {
    actions   = ["sqs:SendMessage"]
    resources = [aws_sqs_queue.statsbook.arn]
  }
  statement {
    actions = ["ssm:GetParameter"]
    resources = [
      aws_ssm_parameter.token_key.arn,
      aws_ssm_parameter.hnso_auth.arn,
      aws_ssm_parameter.origin_verify.arn,
    ]
  }
  statement {
    actions   = ["s3:PutObject", "s3:DeleteObject"]
    resources = ["${aws_s3_bucket.site.arn}/sponsors/*"]
  }
}

data "aws_iam_policy_document" "worker" {
  statement {
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${aws_cloudwatch_log_group.worker.arn}:*"]
  }
  statement {
    actions   = ["dsql:DbConnect"]
    resources = [aws_dsql_cluster.jamline.arn]
  }
  statement {
    actions   = ["sqs:ReceiveMessage", "sqs:DeleteMessage", "sqs:GetQueueAttributes"]
    resources = [aws_sqs_queue.statsbook.arn]
  }
  statement {
    actions   = ["s3:GetObject", "s3:PutObject"]
    resources = ["${aws_s3_bucket.site.arn}/statsbook/*"]
  }
}

resource "aws_iam_role_policy" "api" {
  name   = "${local.name_prefix}-api"
  role   = aws_iam_role.api.id
  policy = data.aws_iam_policy_document.api.json
}

resource "aws_iam_role_policy" "worker" {
  name   = "${local.name_prefix}-statsbook-worker"
  role   = aws_iam_role.worker.id
  policy = data.aws_iam_policy_document.worker.json
}

resource "aws_lambda_function" "api" {
  function_name                  = "${local.name_prefix}-api"
  role                           = aws_iam_role.api.arn
  runtime                        = "provided.al2023"
  architectures                  = ["arm64"]
  handler                        = "bootstrap"
  filename                       = local.api_zip
  source_code_hash               = fileexists(local.api_zip) ? filebase64sha256(local.api_zip) : null
  reserved_concurrent_executions = var.api_reserved_concurrency
  memory_size                    = 256
  timeout                        = 29

  environment {
    variables = {
      DSQL_ENDPOINT       = local.dsql_endpoint
      DSQL_USER           = var.dsql_user
      APPSYNC_HTTP_DNS    = aws_appsync_api.jamline.dns["HTTP"]
      STATSBOOK_QUEUE_URL = aws_sqs_queue.statsbook.url
      SITE_BUCKET         = aws_s3_bucket.site.bucket
      TOKEN_KEY_PARAM     = aws_ssm_parameter.token_key.name
      HNSO_AUTH_PARAM     = aws_ssm_parameter.hnso_auth.name
      ORIGIN_VERIFY_PARAM = aws_ssm_parameter.origin_verify.name
    }
  }

  lifecycle {
    precondition {
      condition     = fileexists(local.api_zip)
      error_message = "Missing ${local.api_zip}; build cmd/api into bin/api.zip before planning or applying."
    }
  }

  depends_on = [aws_cloudwatch_log_group.api]
}

resource "aws_lambda_function" "worker" {
  function_name                  = "${local.name_prefix}-statsbook-worker"
  role                           = aws_iam_role.worker.arn
  runtime                        = "provided.al2023"
  architectures                  = ["arm64"]
  handler                        = "bootstrap"
  filename                       = local.worker_zip
  source_code_hash               = fileexists(local.worker_zip) ? filebase64sha256(local.worker_zip) : null
  reserved_concurrent_executions = var.worker_reserved_concurrency
  memory_size                    = 512
  timeout                        = 60

  environment {
    variables = {
      DSQL_ENDPOINT = local.dsql_endpoint
      DSQL_USER     = var.dsql_user
      SITE_BUCKET   = aws_s3_bucket.site.bucket
    }
  }

  lifecycle {
    precondition {
      condition     = fileexists(local.worker_zip)
      error_message = "Missing ${local.worker_zip}; build cmd/worker into bin/worker.zip before planning or applying."
    }
  }

  depends_on = [aws_cloudwatch_log_group.worker]
}

resource "aws_lambda_event_source_mapping" "statsbook" {
  event_source_arn        = aws_sqs_queue.statsbook.arn
  function_name           = aws_lambda_function.worker.arn
  batch_size              = 1
  function_response_types = ["ReportBatchItemFailures"]

  scaling_config {
    maximum_concurrency = 2
  }
}
