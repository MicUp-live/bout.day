variable "domain_name" {
  description = "Primary domain name for JamLine"
  type        = string
  default     = "jamline.app"
}

variable "aws_region" {
  description = "Primary AWS region for JamLine compute and Aurora DSQL"
  type        = string
  default     = "us-east-2"
}

variable "budget_limit_usd" {
  description = "Monthly AWS cost budget cap in USD"
  type        = string
  default     = "5.0"
}

variable "alert_email" {
  description = "Email address for AWS Budgets cost alerts"
  type        = string
  sensitive   = true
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
}
