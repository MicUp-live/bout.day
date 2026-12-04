resource "aws_appsync_api" "jamline" {
  name = "jamline-events"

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
  }
}

# Anonymous spectators subscribe with this public key; publishing stays IAM-only from the api Lambda.
resource "aws_appsync_api_key" "public_subscribe" {
  api_id  = aws_appsync_api.jamline.api_id
  expires = timeadd(plantimestamp(), "8760h")

  lifecycle {
    ignore_changes = [expires]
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

  # /nso and /hnso stay closed until the scoped-JWT subscribe authorizer exists; only /bouts/{id}/public is open.
  code_handlers = <<-JS
    import { util } from '@aws-appsync/utils';

    export function onSubscribe(ctx) {
      const segments = ctx.info.channel.segments;
      if (segments.length !== 3 || segments[2] !== 'public') {
        util.unauthorized();
      }
    }
  JS
}
