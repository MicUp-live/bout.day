resource "aws_route53_zone" "jamline" {
  name = var.domain_name
}

resource "aws_route53domains_registered_domain" "jamline" {
  provider    = aws.us_east_1
  domain_name = var.domain_name

  auto_renew         = true
  transfer_lock      = true
  admin_privacy      = true
  registrant_privacy = true
  tech_privacy       = true

  admin_contact {
    first_name     = var.registrant_contact.first_name
    last_name      = var.registrant_contact.last_name
    email          = var.registrant_contact.email
    phone_number   = var.registrant_contact.phone_number
    address_line_1 = var.registrant_contact.address_line_1
    city           = var.registrant_contact.city
    state          = var.registrant_contact.state
    zip_code       = var.registrant_contact.zip_code
    country_code   = var.registrant_contact.country_code
    contact_type   = var.registrant_contact.contact_type
  }

  registrant_contact {
    first_name     = var.registrant_contact.first_name
    last_name      = var.registrant_contact.last_name
    email          = var.registrant_contact.email
    phone_number   = var.registrant_contact.phone_number
    address_line_1 = var.registrant_contact.address_line_1
    city           = var.registrant_contact.city
    state          = var.registrant_contact.state
    zip_code       = var.registrant_contact.zip_code
    country_code   = var.registrant_contact.country_code
    contact_type   = var.registrant_contact.contact_type
  }

  tech_contact {
    first_name     = var.registrant_contact.first_name
    last_name      = var.registrant_contact.last_name
    email          = var.registrant_contact.email
    phone_number   = var.registrant_contact.phone_number
    address_line_1 = var.registrant_contact.address_line_1
    city           = var.registrant_contact.city
    state          = var.registrant_contact.state
    zip_code       = var.registrant_contact.zip_code
    country_code   = var.registrant_contact.country_code
    contact_type   = var.registrant_contact.contact_type
  }

  dynamic "name_server" {
    for_each = aws_route53_zone.jamline.name_servers
    content {
      name = name_server.value
    }
  }
}

resource "aws_acm_certificate" "jamline" {
  provider                  = aws.us_east_1
  domain_name               = var.domain_name
  subject_alternative_names = ["*.${var.domain_name}"]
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
  zone_id         = aws_route53_zone.jamline.zone_id
}

resource "aws_acm_certificate_validation" "jamline" {
  provider                = aws.us_east_1
  certificate_arn         = aws_acm_certificate.jamline.arn
  validation_record_fqdns = [for record in aws_route53_record.cert_validation : record.fqdn]
}
