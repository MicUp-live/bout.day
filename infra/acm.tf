resource "aws_acm_certificate" "jamline" {
  provider                  = aws.us_east_1
  domain_name               = local.app_domain
  subject_alternative_names = var.environment == "prod" ? [local.www_domain] : []
  validation_method         = "DNS"

  lifecycle {
    create_before_destroy = true
  }
}

resource "aws_acm_certificate_validation" "jamline" {
  provider                = aws.us_east_1
  certificate_arn         = aws_acm_certificate.jamline.arn
  validation_record_fqdns = [for record in aws_route53_record.cert_validation : record.fqdn]
}
