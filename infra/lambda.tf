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
  name              = "/aws/lambda/jamline-api"
  retention_in_days = 14
}

resource "aws_cloudwatch_log_group" "worker" {
  name              = "/aws/lambda/jamline-statsbook-worker"
  retention_in_days = 14
}

resource "aws_iam_role" "api" {
  name               = "jamline-api"
  assume_role_policy = data.aws_iam_policy_document.lambda_assume.json
}

resource "aws_iam_role" "worker" {
  name               = "jamline-statsbook-worker"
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
}

resource "aws_iam_role_policy" "api" {
  name   = "jamline-api"
  role   = aws_iam_role.api.id
  policy = data.aws_iam_policy_document.api.json
}

resource "aws_iam_role_policy" "worker" {
  name   = "jamline-statsbook-worker"
  role   = aws_iam_role.worker.id
  policy = data.aws_iam_policy_document.worker.json
}

resource "aws_lambda_function" "api" {
  function_name    = "jamline-api"
  role             = aws_iam_role.api.arn
  runtime          = "provided.al2023"
  architectures    = ["arm64"]
  handler          = "bootstrap"
  filename         = local.api_zip
  source_code_hash = try(filebase64sha256(local.api_zip), null)
  memory_size      = 256
  timeout          = 29

  environment {
    variables = {
      DSQL_ENDPOINT       = local.dsql_endpoint
      APPSYNC_HTTP_DNS    = aws_appsync_api.jamline.dns["HTTP"]
      STATSBOOK_QUEUE_URL = aws_sqs_queue.statsbook.url
    }
  }

  depends_on = [aws_cloudwatch_log_group.api]
}

resource "aws_lambda_function" "worker" {
  function_name    = "jamline-statsbook-worker"
  role             = aws_iam_role.worker.arn
  runtime          = "provided.al2023"
  architectures    = ["arm64"]
  handler          = "bootstrap"
  filename         = local.worker_zip
  source_code_hash = try(filebase64sha256(local.worker_zip), null)
  memory_size      = 512
  timeout          = 60

  environment {
    variables = {
      DSQL_ENDPOINT = local.dsql_endpoint
    }
  }

  depends_on = [aws_cloudwatch_log_group.worker]
}

resource "aws_lambda_event_source_mapping" "statsbook" {
  event_source_arn = aws_sqs_queue.statsbook.arn
  function_name    = aws_lambda_function.worker.arn
  batch_size       = 1
}
