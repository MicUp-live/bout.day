resource "aws_apigatewayv2_api" "jamline" {
  name          = "${local.name_prefix}-api"
  protocol_type = "HTTP"

  cors_configuration {
    allow_origins     = local.allowed_origins
    allow_methods     = ["GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"]
    allow_headers     = ["Authorization", "Content-Type", "Idempotency-Key"]
    expose_headers    = ["Idempotency-Replayed"]
    allow_credentials = false
    max_age           = 3600
  }
}

resource "aws_apigatewayv2_integration" "api" {
  api_id                 = aws_apigatewayv2_api.jamline.id
  integration_type       = "AWS_PROXY"
  integration_uri        = aws_lambda_function.api.invoke_arn
  payload_format_version = "2.0"
}

# One proxy route keeps API Gateway path parameters from conflicting ({id} vs {code}); the Go handler owns routing.
resource "aws_apigatewayv2_route" "api" {
  api_id    = aws_apigatewayv2_api.jamline.id
  route_key = "ANY /api/{proxy+}"
  target    = "integrations/${aws_apigatewayv2_integration.api.id}"
}

# Explicit public routes use {id} consistently (Go http.ServeMux reads rawPath, avoiding {id} vs {code} conflicts)
# so stage route_settings can throttle unauthenticated traffic separately from NSO commands.
resource "aws_apigatewayv2_route" "role_requests" {
  api_id    = aws_apigatewayv2_api.jamline.id
  route_key = "POST /api/bouts/{id}/role-requests"
  target    = "integrations/${aws_apigatewayv2_integration.api.id}"
}

resource "aws_apigatewayv2_route" "role_request_poll" {
  api_id    = aws_apigatewayv2_api.jamline.id
  route_key = "GET /api/bouts/{id}/role-requests/{rid}"
  target    = "integrations/${aws_apigatewayv2_integration.api.id}"
}

# Credential endpoints get the same 5 req/s ceiling as role requests to blunt credential stuffing. Recovery hashes a new
# password (Argon2id) and the passkey ceremonies write a challenge row, so none of them may fall through to the 200 req/s proxy route.
resource "aws_apigatewayv2_route" "auth" {
  for_each = toset([
    "POST /api/auth/login",
    "POST /api/auth/register",
    "POST /api/auth/recover",
    "POST /api/auth/passkeys/login/options",
    "POST /api/auth/passkeys/login/verify",
  ])

  api_id    = aws_apigatewayv2_api.jamline.id
  route_key = each.value
  target    = "integrations/${aws_apigatewayv2_integration.api.id}"
}

resource "aws_apigatewayv2_route" "events" {
  api_id    = aws_apigatewayv2_api.jamline.id
  route_key = "GET /api/bouts/{id}/events"
  target    = "integrations/${aws_apigatewayv2_integration.api.id}"
}

resource "aws_apigatewayv2_route" "public_snapshot" {
  api_id    = aws_apigatewayv2_api.jamline.id
  route_key = "GET /api/bouts/{id}/public-snapshot"
  target    = "integrations/${aws_apigatewayv2_integration.api.id}"
}

resource "aws_apigatewayv2_route" "sponsor_upload_url" {
  api_id    = aws_apigatewayv2_api.jamline.id
  route_key = "POST /api/sponsors/upload-url"
  target    = "integrations/${aws_apigatewayv2_integration.api.id}"
}

resource "aws_apigatewayv2_route" "time" {
  api_id    = aws_apigatewayv2_api.jamline.id
  route_key = "GET /api/time"
  target    = "integrations/${aws_apigatewayv2_integration.api.id}"
}

# Access logs were disabled to prevent CloudWatch vended-log ingestion amplification during 404/bot floods.
# Forget the existing log group without destroying it so deployguard permits automatic rollout.
removed {
  from = aws_cloudwatch_log_group.apigateway
  lifecycle {
    destroy = false
  }
}

# Budget trade-off (ENG-I13): AWS WAFv2 ($5/mo base + $1/rule/mo) exceeds the $5/mo budget cap.
# Compensating controls: per-route throttles below, CloudFront 2s cache, and X-Origin-Verify.
#trivy:ignore:AVD-AWS-0004 API Gateway vended access logs amplify CloudWatch ingestion cost under bot floods; Lambda slog covers errors.
resource "aws_apigatewayv2_stage" "default" {
  api_id      = aws_apigatewayv2_api.jamline.id
  name        = "$default"
  auto_deploy = true

  default_route_settings {
    throttling_rate_limit  = 40
    throttling_burst_limit = 80
  }

  route_settings {
    route_key              = aws_apigatewayv2_route.role_requests.route_key
    throttling_rate_limit  = 5
    throttling_burst_limit = 10
  }

  route_settings {
    route_key              = aws_apigatewayv2_route.role_request_poll.route_key
    throttling_rate_limit  = 30
    throttling_burst_limit = 60
  }

  dynamic "route_settings" {
    for_each = aws_apigatewayv2_route.auth
    content {
      route_key              = route_settings.value.route_key
      throttling_rate_limit  = 5
      throttling_burst_limit = 10
    }
  }

  route_settings {
    route_key              = aws_apigatewayv2_route.events.route_key
    throttling_rate_limit  = 20
    throttling_burst_limit = 40
  }

  route_settings {
    route_key              = aws_apigatewayv2_route.public_snapshot.route_key
    throttling_rate_limit  = 30
    throttling_burst_limit = 60
  }

  route_settings {
    route_key              = aws_apigatewayv2_route.sponsor_upload_url.route_key
    throttling_rate_limit  = 5
    throttling_burst_limit = 10
  }

  route_settings {
    route_key              = aws_apigatewayv2_route.time.route_key
    throttling_rate_limit  = 20
    throttling_burst_limit = 40
  }
}

resource "aws_lambda_permission" "apigateway_invoke_api" {
  statement_id  = "AllowHttpApiInvoke"
  action        = "lambda:InvokeFunction"
  function_name = aws_lambda_function.api.function_name
  principal     = "apigateway.amazonaws.com"
  source_arn    = "${aws_apigatewayv2_api.jamline.execution_arn}/*/*"
}
