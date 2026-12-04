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

resource "aws_appsync_api" "jamline" {
  name = "${local.name_prefix}-events"

  event_config {
    auth_provider {
      auth_type = "API_KEY"
    }
    auth_provider {
      auth_type = "AWS_IAM"
    }

    connection_auth_mode {
      auth_type = "API_KEY"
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

resource "aws_appsync_channel_namespace" "bouts" {
  api_id = aws_appsync_api.jamline.api_id
  name   = "bouts"

  publish_auth_mode {
    auth_type = "AWS_IAM"
  }
  subscribe_auth_mode {
    auth_type = "API_KEY"
  }

  # M3/M4 authorizer boundary: /bouts/{id}/nso and /bouts/{id}/hnso stay fail-closed until the Milestone 3-4
  # Lambda authorizer binary exists; once wired, add AWS_LAMBDA auth_provider/subscribe_auth_mode and verify
  # ctx.identity.resolverContext claims (bout_id + role) in onSubscribe. Meanwhile rolelocks.go publishes via
  # AWS_IAM and NSO/HNSO clients catch up via authenticated HTTP GET /api/bouts/{id}/events and role-locks.
  code_handlers = <<-JS
    import { util } from '@aws-appsync/utils';

    export function onSubscribe(ctx) {
      const segments = ctx.info.channel.segments;
      if (segments.length !== 3 || segments[0] !== 'bouts' || !segments[1] || segments[2] !== 'public') {
        util.unauthorized();
      }
    }
  JS
}
