data "aws_iam_policy_document" "appsync_assume" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["appsync.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "appsync_logs" {
  name               = "${local.name_prefix}-appsync-logs"
  assume_role_policy = data.aws_iam_policy_document.appsync_assume.json
}

data "aws_iam_policy_document" "appsync_logs" {
  statement {
    actions   = ["logs:CreateLogGroup", "logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["arn:aws:logs:${var.aws_region}:*:log-group:/aws/appsync/apis/*"]
  }
}

resource "aws_iam_role_policy" "appsync_logs" {
  name   = "${local.name_prefix}-appsync-logs"
  role   = aws_iam_role.appsync_logs.id
  policy = data.aws_iam_policy_document.appsync_logs.json
}

# Spectators connect with the public API key; NSO and Head NSO clients connect with their role token, which the
# appsync-auth Lambda verifies on every connect and subscribe (ttl 0 so a revoked or cross-bout token is never cached).
resource "aws_appsync_api" "jamline" {
  name = "${local.name_prefix}-events"

  event_config {
    auth_provider {
      auth_type = "API_KEY"
    }
    auth_provider {
      auth_type = "AWS_IAM"
    }
    auth_provider {
      auth_type = "AWS_LAMBDA"
      lambda_authorizer_config {
        authorizer_uri                   = aws_lambda_function.appsync_auth.arn
        authorizer_result_ttl_in_seconds = 0
      }
    }

    connection_auth_mode {
      auth_type = "API_KEY"
    }
    connection_auth_mode {
      auth_type = "AWS_LAMBDA"
    }
    default_publish_auth_mode {
      auth_type = "AWS_IAM"
    }
    default_subscribe_auth_mode {
      auth_type = "API_KEY"
    }

    log_config {
      cloudwatch_logs_role_arn = aws_iam_role.appsync_logs.arn
      log_level                = "ERROR"
    }
  }

  depends_on = [aws_lambda_permission.appsync_auth]
}

resource "aws_cloudwatch_log_group" "appsync" {
  name              = "/aws/appsync/apis/${aws_appsync_api.jamline.api_id}"
  retention_in_days = 14
}

# Overlapping multi-slot public keys avoid plantimestamp()/ignore_changes and uncached external providers:
# add a new slot in var.appsync_public_keys, switch var.appsync_active_key_slot, then remove the old slot.
resource "aws_appsync_api_key" "public_subscribe" {
  for_each = var.appsync_public_keys

  api_id      = aws_appsync_api.jamline.api_id
  description = "JamLine ${var.environment} public subscribe key (${each.key}, expires ${each.value.expires})"
  expires     = each.value.expires
}

resource "aws_ssm_parameter" "appsync_public_key" {
  name        = "/${var.environment}/jamline/appsync-public-key"
  description = "Active public subscribe AppSync key (slot ${var.appsync_active_key_slot})"
  type        = "String"
  tier        = "Standard"
  value       = aws_appsync_api_key.public_subscribe[var.appsync_active_key_slot].key

  lifecycle {
    precondition {
      condition     = contains(keys(var.appsync_public_keys), var.appsync_active_key_slot)
      error_message = "appsync_active_key_slot must match a key in appsync_public_keys."
    }
  }
}

locals {
  # Channels are /{namespace}/{bout_id}. Only the api Lambda publishes (IAM); subscribe modes decide who reads.
  appsync_namespaces = {
    public = ["API_KEY", "AWS_LAMBDA"]
    nso    = ["AWS_LAMBDA"]
    hnso   = ["AWS_LAMBDA"]
  }
}

resource "aws_appsync_channel_namespace" "bout" {
  for_each = local.appsync_namespaces

  api_id = aws_appsync_api.jamline.api_id
  name   = each.key

  publish_auth_mode {
    auth_type = "AWS_IAM"
  }
  dynamic "subscribe_auth_mode" {
    for_each = each.value
    content {
      auth_type = subscribe_auth_mode.value
    }
  }

  # The authorizer already binds the channel to the token's bout and role; this refuses wildcard and nested channels
  # for API-key spectators too, so /public/* cannot be used to watch every bout at once.
  code_handlers = <<-JS
    import { util } from '@aws-appsync/utils';

    export function onSubscribe(ctx) {
      const segments = ctx.info.channel.segments;
      if (segments.length !== 2 || segments[0] !== '${each.key}' || !util.matches('^b-[0-9a-f]{20}$', segments[1])) {
        util.unauthorized();
      }
    }
  JS
}
