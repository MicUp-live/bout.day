locals {
  contact = {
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
}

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

  dynamic "admin_contact" {
    for_each = [local.contact]
    content {
      first_name     = admin_contact.value.first_name
      last_name      = admin_contact.value.last_name
      email          = admin_contact.value.email
      phone_number   = admin_contact.value.phone_number
      address_line_1 = admin_contact.value.address_line_1
      city           = admin_contact.value.city
      state          = admin_contact.value.state
      zip_code       = admin_contact.value.zip_code
      country_code   = admin_contact.value.country_code
      contact_type   = admin_contact.value.contact_type
    }
  }

  dynamic "registrant_contact" {
    for_each = [local.contact]
    content {
      first_name     = registrant_contact.value.first_name
      last_name      = registrant_contact.value.last_name
      email          = registrant_contact.value.email
      phone_number   = registrant_contact.value.phone_number
      address_line_1 = registrant_contact.value.address_line_1
      city           = registrant_contact.value.city
      state          = registrant_contact.value.state
      zip_code       = registrant_contact.value.zip_code
      country_code   = registrant_contact.value.country_code
      contact_type   = registrant_contact.value.contact_type
    }
  }

  dynamic "tech_contact" {
    for_each = [local.contact]
    content {
      first_name     = tech_contact.value.first_name
      last_name      = tech_contact.value.last_name
      email          = tech_contact.value.email
      phone_number   = tech_contact.value.phone_number
      address_line_1 = tech_contact.value.address_line_1
      city           = tech_contact.value.city
      state          = tech_contact.value.state
      zip_code       = tech_contact.value.zip_code
      country_code   = tech_contact.value.country_code
      contact_type   = tech_contact.value.contact_type
    }
  }

  dynamic "name_server" {
    for_each = aws_route53_zone.jamline.name_servers
    content {
      name = name_server.value
    }
  }
}
