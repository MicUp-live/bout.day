output "domain_name" {
  description = "Primary application domain name for this JamLine environment"
  value       = local.app_domain
}

output "hosted_zone_id" {
  description = "Route 53 hosted zone ID"
  value       = data.aws_route53_zone.jamline.zone_id
}

output "acm_certificate_arn" {
  description = "Validated us-east-1 ACM certificate ARN for CloudFront"
  value       = aws_acm_certificate_validation.jamline.certificate_arn
}

output "api_endpoint" {
  description = "HTTP API v2 invoke URL behind CloudFront /api/*"
  value       = aws_apigatewayv2_api.jamline.api_endpoint
}

output "cloudfront_distribution_id" {
  description = "CloudFront distribution ID for cache invalidation during web deploys"
  value       = aws_cloudfront_distribution.jamline.id
}

output "cloudfront_domain_name" {
  description = "CloudFront distribution domain for the SPA, media, and /api/*"
  value       = aws_cloudfront_distribution.jamline.domain_name
}

output "site_bucket" {
  description = "Private S3 bucket for the SPA bundle, sponsor media, and StatsBook exports"
  value       = aws_s3_bucket.site.bucket
}

output "statsbook_queue_url" {
  description = "SQS queue URL for StatsBook export jobs"
  value       = aws_sqs_queue.statsbook.url
}

output "dsql_endpoint" {
  description = "Aurora DSQL cluster endpoint for IAM token auth"
  value       = local.dsql_endpoint
}

output "dsql_user" {
  description = "Aurora DSQL application database role name"
  value       = var.dsql_user
}

output "api_lambda_role_arn" {
  description = "IAM role ARN for the api Lambda (used for Aurora DSQL AWS IAM GRANT)"
  value       = aws_iam_role.api.arn
}

output "worker_lambda_role_arn" {
  description = "IAM role ARN for the statsbook worker Lambda (used for Aurora DSQL AWS IAM GRANT)"
  value       = aws_iam_role.worker.arn
}

output "appsync_events_dns" {
  description = "AppSync Events HTTP and realtime endpoints"
  value       = aws_appsync_api.jamline.dns
}

output "appsync_public_api_key" {
  description = "Public subscribe-only API key embedded in the SPA"
  value       = nonsensitive(aws_appsync_api_key.public_subscribe[var.appsync_active_key_slot].key)
}
