data "aws_route53_zone" "jamline" {
  name         = var.domain_name
  private_zone = false
}

resource "aws_acm_certificate" "jamline" {
  provider                  = aws.us_east_1
  domain_name               = local.app_domain
  subject_alternative_names = var.environment == "prod" ? [local.www_domain] : []
  validation_method         = "DNS"

  lifecycle {
    create_before_destroy = true
  }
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

resource "aws_acm_certificate_validation" "jamline" {
  provider                = aws.us_east_1
  certificate_arn         = aws_acm_certificate.jamline.arn
  validation_record_fqdns = [for record in aws_route53_record.cert_validation : record.fqdn]
}
