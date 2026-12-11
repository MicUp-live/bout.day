locals {
  api_zip          = "${path.module}/../bin/api.zip"
  worker_zip       = "${path.module}/../bin/worker.zip"
  appsync_auth_zip = "${path.module}/../bin/appsync-auth.zip"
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

resource "aws_cloudwatch_log_group" "appsync_auth" {
  name              = "/aws/lambda/${local.name_prefix}-appsync-auth"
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

resource "aws_iam_role" "appsync_auth" {
  name               = "${local.name_prefix}-appsync-auth"
  assume_role_policy = data.aws_iam_policy_document.lambda_assume.json
}

# api and worker connect to Aurora DSQL as admin (dsql:DbConnectAdmin), so no per-role database GRANT is needed.
data "aws_iam_policy_document" "api" {
  statement {
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${aws_cloudwatch_log_group.api.arn}:*"]
  }
  statement {
    actions   = ["dsql:DbConnectAdmin"]
    resources = [aws_dsql_cluster.jamline.arn]
  }
  statement {
    actions   = ["appsync:EventPublish"]
    resources = [for ns in aws_appsync_channel_namespace.bout : ns.channel_namespace_arn]
  }
  statement {
    actions   = ["sqs:SendMessage"]
    resources = [aws_sqs_queue.statsbook.arn]
  }
  statement {
    actions = ["ssm:GetParameter"]
    resources = concat(local.token_key_arns, [
      aws_ssm_parameter.appsync_public_key.arn,
      local.origin_verify_arn,
    ])
  }
  # Presigned sponsor uploads and StatsBook downloads are signed with this role, so it needs the object rights itself.
  statement {
    actions   = ["s3:PutObject", "s3:DeleteObject"]
    resources = ["${aws_s3_bucket.site.arn}/sponsors/*"]
  }
  statement {
    actions   = ["s3:GetObject", "s3:DeleteObject"]
    resources = ["${aws_s3_bucket.statsbooks.arn}/statsbooks/*"]
  }
  statement {
    actions   = ["s3:PutObject", "s3:DeleteObject"]
    resources = ["${aws_s3_bucket.statsbooks.arn}/templates/*"]
  }
}

data "aws_iam_policy_document" "worker" {
  statement {
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${aws_cloudwatch_log_group.worker.arn}:*"]
  }
  statement {
    actions   = ["dsql:DbConnectAdmin"]
    resources = [aws_dsql_cluster.jamline.arn]
  }
  statement {
    actions   = ["sqs:ReceiveMessage", "sqs:DeleteMessage", "sqs:GetQueueAttributes"]
    resources = [aws_sqs_queue.statsbook.arn]
  }
  statement {
    actions   = ["ssm:GetParameter"]
    resources = local.token_key_arns
  }
  statement {
    actions   = ["s3:PutObject"]
    resources = ["${aws_s3_bucket.statsbooks.arn}/statsbooks/*"]
  }
  statement {
    actions   = ["s3:GetObject"]
    resources = ["${aws_s3_bucket.statsbooks.arn}/templates/*"]
  }
}

data "aws_iam_policy_document" "appsync_auth" {
  statement {
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${aws_cloudwatch_log_group.appsync_auth.arn}:*"]
  }
  statement {
    actions   = ["ssm:GetParameter"]
    resources = local.token_key_arns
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

resource "aws_iam_role_policy" "appsync_auth" {
  name   = "${local.name_prefix}-appsync-auth"
  role   = aws_iam_role.appsync_auth.id
  policy = data.aws_iam_policy_document.appsync_auth.json
}

# No reserved_concurrent_executions: new accounts start at 10 concurrent executions and reserving any would starve the
# other functions; API Gateway throttles and the SQS mapping's maximum_concurrency bound the load instead.
resource "aws_lambda_function" "api" {
  function_name    = "${local.name_prefix}-api"
  role             = aws_iam_role.api.arn
  runtime          = "provided.al2023"
  architectures    = ["arm64"]
  handler          = "bootstrap"
  filename         = local.api_zip
  source_code_hash = fileexists(local.api_zip) ? filebase64sha256(local.api_zip) : null
  memory_size      = 256
  timeout          = 29

  environment {
    variables = {
      DSQL_ENDPOINT            = local.dsql_endpoint
      TOKEN_KEY_PARAM          = local.token_key_param
      PREVIOUS_TOKEN_KEY_PARAM = local.previous_token_key_param
      ORIGIN_VERIFY_PARAM      = local.origin_verify_param
      APPSYNC_HTTP_DOMAIN      = aws_appsync_api.jamline.dns["HTTP"]
      APPSYNC_REALTIME_DOMAIN  = aws_appsync_api.jamline.dns["REALTIME"]
      APPSYNC_PUBLIC_KEY_PARAM = aws_ssm_parameter.appsync_public_key.name
      SITE_ORIGIN              = "https://${local.app_domain}"
      SITE_BUCKET              = aws_s3_bucket.site.bucket
      STATSBOOK_BUCKET         = aws_s3_bucket.statsbooks.bucket
      STATSBOOK_QUEUE_URL      = aws_sqs_queue.statsbook.url
      DISABLE_REGISTRATION     = tostring(var.disable_registration)
      LOG_LEVEL                = var.log_level
    }
  }

  lifecycle {
    precondition {
      condition     = fileexists(local.api_zip)
      error_message = "Missing ${local.api_zip}; run mise run build:api before planning or applying."
    }
  }

  depends_on = [aws_cloudwatch_log_group.api]
}

resource "aws_lambda_function" "worker" {
  function_name    = "${local.name_prefix}-statsbook-worker"
  role             = aws_iam_role.worker.arn
  runtime          = "provided.al2023"
  architectures    = ["arm64"]
  handler          = "bootstrap"
  filename         = local.worker_zip
  source_code_hash = fileexists(local.worker_zip) ? filebase64sha256(local.worker_zip) : null
  memory_size      = 512
  timeout          = 60

  environment {
    variables = {
      DSQL_ENDPOINT            = local.dsql_endpoint
      TOKEN_KEY_PARAM          = local.token_key_param
      PREVIOUS_TOKEN_KEY_PARAM = local.previous_token_key_param
      STATSBOOK_BUCKET         = aws_s3_bucket.statsbooks.bucket
      LOG_LEVEL                = var.log_level
    }
  }

  lifecycle {
    precondition {
      condition     = fileexists(local.worker_zip)
      error_message = "Missing ${local.worker_zip}; run mise run build:worker before planning or applying."
    }
  }

  depends_on = [aws_cloudwatch_log_group.worker]
}

resource "aws_lambda_function" "appsync_auth" {
  function_name    = "${local.name_prefix}-appsync-auth"
  role             = aws_iam_role.appsync_auth.arn
  runtime          = "provided.al2023"
  architectures    = ["arm64"]
  handler          = "bootstrap"
  filename         = local.appsync_auth_zip
  source_code_hash = fileexists(local.appsync_auth_zip) ? filebase64sha256(local.appsync_auth_zip) : null
  memory_size      = 128
  timeout          = 5

  environment {
    variables = {
      TOKEN_KEY_PARAM          = local.token_key_param
      PREVIOUS_TOKEN_KEY_PARAM = local.previous_token_key_param
      LOG_LEVEL                = var.log_level
    }
  }

  lifecycle {
    precondition {
      condition     = fileexists(local.appsync_auth_zip)
      error_message = "Missing ${local.appsync_auth_zip}; run mise run build:appsync-auth before planning or applying."
    }
  }

  depends_on = [aws_cloudwatch_log_group.appsync_auth]
}

# AppSync invokes the authorizer as a service principal scoped to this account; the API ARN cannot be the source
# because the API itself references the function, so the account condition is what stops other accounts' APIs.
#trivy:ignore:AVD-AWS-0067 Scoped via source_account; referencing aws_appsync_api.jamline.api_arn creates a cycle with depends_on.
resource "aws_lambda_permission" "appsync_auth" {
  statement_id   = "AllowAppSyncEventsAuthorizer"
  action         = "lambda:InvokeFunction"
  function_name  = aws_lambda_function.appsync_auth.function_name
  principal      = "appsync.amazonaws.com"
  source_account = data.aws_caller_identity.current.account_id
}

data "aws_caller_identity" "current" {}

resource "aws_lambda_event_source_mapping" "statsbook" {
  event_source_arn        = aws_sqs_queue.statsbook.arn
  function_name           = aws_lambda_function.worker.arn
  batch_size              = 1
  function_response_types = ["ReportBatchItemFailures"]

  scaling_config {
    maximum_concurrency = 2
  }
}
