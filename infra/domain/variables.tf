variable "domain_name" {
  description = "Primary domain name for bout.day (e.g., bout.day)"
  type        = string
  default     = "bout.day"

  validation {
    condition     = can(regex("^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$", var.domain_name))
    error_message = "domain_name must be a valid lowercase FQDN without a trailing dot."
  }
}

variable "aws_region" {
  description = "Primary AWS region for JamLine bootstrap stack"
  type        = string
  default     = "us-east-2"

  validation {
    condition     = can(regex("^[a-z]{2}(-[a-z]+)+-[0-9]+$", var.aws_region))
    error_message = "aws_region must be a valid AWS region identifier (e.g., us-east-2)."
  }
}

variable "environment" {
  description = "Environment label for shared domain tags"
  type        = string
  default     = "shared"

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{0,15}$", var.environment))
    error_message = "environment must start with a lowercase letter and contain at most 16 lowercase alphanumeric or hyphen characters."
  }
}

variable "registrant_contact" {
  description = "WHOIS contact details used for domain registration (admin, registrant, and tech)"
  type = object({
    first_name     = string
    last_name      = string
    email          = string
    phone_number   = string
    address_line_1 = string
    city           = string
    state          = string
    zip_code       = string
    country_code   = string
    contact_type   = optional(string, "PERSON")
  })
  sensitive = true

  validation {
    condition = (
      length(trimspace(var.registrant_contact.first_name)) > 0 &&
      length(trimspace(var.registrant_contact.last_name)) > 0 &&
      length(trimspace(var.registrant_contact.address_line_1)) > 0 &&
      length(trimspace(var.registrant_contact.city)) > 0 &&
      length(trimspace(var.registrant_contact.state)) > 0 &&
      length(trimspace(var.registrant_contact.zip_code)) > 0 &&
      can(regex("^[^@\\s]+@[^@\\s]+\\.[^@\\s]+$", var.registrant_contact.email)) &&
      can(regex("^\\+[0-9]{1,3}\\.[0-9]{4,14}$", var.registrant_contact.phone_number)) &&
      can(regex("^[A-Z]{2}$", var.registrant_contact.country_code)) &&
      contains(["PERSON", "COMPANY", "ASSOCIATION", "PUBLIC_BODY", "RESELLER"], var.registrant_contact.contact_type)
    )
    error_message = "registrant_contact must include non-empty name/address fields, valid email, Route53 E.164 phone (+CC.NNNNNNNNNN), 2-letter uppercase country_code, and valid contact_type."
  }
}
