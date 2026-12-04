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
