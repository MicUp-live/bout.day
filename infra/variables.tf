variable "hosted_zone_name" {
  description = "Existing Route 53 public hosted zone domain name (e.g., micup.live or jamline.app)"
  type        = string
  default     = "micup.live"

  validation {
    condition     = can(regex("^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$", var.hosted_zone_name))
    error_message = "hosted_zone_name must be a valid lowercase FQDN without a trailing dot."
  }
}

variable "subdomain" {
  description = "Subdomain label inside hosted_zone_name (e.g., jamline for jamline.micup.live; empty string for apex)"
  type        = string
  default     = "jamline"

  validation {
    condition     = var.subdomain == "" || can(regex("^[a-z0-9]([a-z0-9-]*[a-z0-9])?$", var.subdomain))
    error_message = "subdomain must be empty or a valid lowercase DNS label."
  }
}

variable "environment" {
  description = "Deployment environment name used to prefix resources and tags (e.g., prod, staging, dev)"
  type        = string
  default     = "prod"

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{0,15}$", var.environment))
    error_message = "environment must start with a lowercase letter and contain at most 16 lowercase alphanumeric or hyphen characters."
  }
}

variable "aws_region" {
  description = "Primary AWS region for JamLine compute and Aurora DSQL"
  type        = string
  default     = "us-east-2"

  validation {
    condition     = can(regex("^[a-z]{2}(-[a-z]+)+-[0-9]+$", var.aws_region))
    error_message = "aws_region must be a valid AWS region identifier (e.g., us-east-2)."
  }
}

variable "budget_limit_usd" {
  description = "Monthly AWS cost budget cap in USD for tagged JamLine resources"
  type        = string
  default     = "5.0"

  validation {
    condition     = can(tonumber(var.budget_limit_usd)) && tonumber(var.budget_limit_usd) > 0
    error_message = "budget_limit_usd must be a positive numeric string."
  }
}

variable "account_budget_limit_usd" {
  description = "Monthly AWS total-account safety budget cap in USD (covers untagged resources, Route 53 domain renewal, and DNS queries)"
  type        = string
  default     = "15.0"

  validation {
    condition     = can(tonumber(var.account_budget_limit_usd)) && tonumber(var.account_budget_limit_usd) > 0
    error_message = "account_budget_limit_usd must be a positive numeric string."
  }
}

variable "alert_email" {
  description = "Email address for AWS Budgets cost alerts and operational CloudWatch alarms"
  type        = string
  sensitive   = true

  validation {
    condition     = can(regex("^[^@\\s]+@[^@\\s]+\\.[^@\\s]+$", var.alert_email))
    error_message = "alert_email must be a valid email address."
  }
}

variable "origin_verify_secret" {
  description = "Shared secret passed by CloudFront in X-Origin-Verify and verified by the API Lambda"
  type        = string
  sensitive   = true

  validation {
    condition     = length(trimspace(var.origin_verify_secret)) >= 32
    error_message = "origin_verify_secret must be at least 32 characters."
  }
}

variable "appsync_public_keys" {
  description = "Map of AppSync public subscribe API key slots to RFC3339 UTC expiration timestamps"
  type = map(object({
    expires = string
  }))

  validation {
    condition = (
      length(var.appsync_public_keys) >= 1 &&
      alltrue([
        for k, v in var.appsync_public_keys :
        can(regex("^[a-z0-9_-]+$", k)) &&
        can(regex("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(Z|[+-][0-9]{2}:[0-9]{2})$", v.expires))
      ])
    )
    error_message = "appsync_public_keys must contain at least one slot with valid key names and RFC3339 expiration timestamps."
  }
}

variable "appsync_active_key_slot" {
  description = "Key slot in appsync_public_keys published as the active public subscribe key"
  type        = string
  default     = "primary"

  validation {
    condition     = can(regex("^[a-z0-9_-]+$", var.appsync_active_key_slot))
    error_message = "appsync_active_key_slot must be a non-empty lowercase identifier."
  }
}

variable "disable_registration" {
  description = "Close POST /api/auth/register once the deployment's Head NSO accounts exist"
  type        = bool
  default     = false
}

variable "activate_cost_allocation_tag" {
  description = "Activate the account-wide 'Project' Cost Explorer tag (enable ~24h after first deploy once Cost Explorer discovers the tag)"
  type        = bool
  default     = false
}

variable "log_level" {
  description = "Lambda slog level (debug, info, warn, error); Lambdas log JSON lines with request_id"
  type        = string
  default     = "info"

  validation {
    condition     = contains(["debug", "info", "warn", "error"], var.log_level)
    error_message = "log_level must be debug, info, warn, or error."
  }
}
