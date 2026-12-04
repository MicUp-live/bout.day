output "domain_name" {
  description = "Registered JamLine domain name"
  value       = aws_route53domains_registered_domain.jamline.domain_name
}

output "hosted_zone_id" {
  description = "Route 53 hosted zone ID"
  value       = aws_route53_zone.jamline.zone_id
}

output "name_servers" {
  description = "Authoritative Route 53 name servers"
  value       = aws_route53_zone.jamline.name_servers
}

output "acm_certificate_arn" {
  description = "Validated us-east-1 ACM certificate ARN for CloudFront"
  value       = aws_acm_certificate_validation.jamline.certificate_arn
}

output "api_endpoint" {
  description = "HTTP API v2 invoke URL behind CloudFront /api/*"
  value       = aws_apigatewayv2_api.jamline.api_endpoint
}

output "cloudfront_domain_name" {
  description = "CloudFront distribution domain for the SPA, media, and /api/*"
  value       = aws_cloudfront_distribution.jamline.domain_name
}

output "site_bucket" {
  description = "Private S3 bucket for the SPA bundle and sponsor media"
  value       = aws_s3_bucket.site.bucket
}

output "dsql_endpoint" {
  description = "Aurora DSQL cluster endpoint for IAM token auth"
  value       = local.dsql_endpoint
}

output "appsync_events_dns" {
  description = "AppSync Events HTTP and realtime endpoints"
  value       = aws_appsync_api.jamline.dns
}

output "appsync_public_api_key" {
  description = "Public subscribe-only API key embedded in the SPA"
  value       = aws_appsync_api_key.public_subscribe.key
  sensitive   = true
}
