data "aws_route53_zone" "jamline" {
  name         = var.domain_name
  private_zone = false
}

resource "aws_route53_record" "cert_validation" {
  for_each = {
    for dvo in aws_acm_certificate.jamline.domain_validation_options : dvo.domain_name => {
      name   = dvo.resource_record_name
      record = dvo.resource_record_value
      type   = dvo.resource_record_type
    }
  }

  allow_overwrite = true
  name            = each.value.name
  records         = [each.value.record]
  ttl             = 60
  type            = each.value.type
  zone_id         = data.aws_route53_zone.jamline.zone_id
}

resource "aws_route53_record" "apex" {
  for_each = toset(["A", "AAAA"])

  zone_id = data.aws_route53_zone.jamline.zone_id
  name    = local.app_domain
  type    = each.value

  alias {
    name                   = aws_cloudfront_distribution.jamline.domain_name
    zone_id                = aws_cloudfront_distribution.jamline.hosted_zone_id
    evaluate_target_health = false
  }
}

resource "aws_route53_record" "www" {
  for_each = var.environment == "prod" ? toset(["A", "AAAA"]) : toset([])

  zone_id = data.aws_route53_zone.jamline.zone_id
  name    = local.www_domain
  type    = each.value

  alias {
    name                   = aws_cloudfront_distribution.jamline.domain_name
    zone_id                = aws_cloudfront_distribution.jamline.hosted_zone_id
    evaluate_target_health = false
  }
}
