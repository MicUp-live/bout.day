locals {
  name_prefix     = "jamline-${var.environment}"
  base_domain     = var.subdomain != "" ? "${var.subdomain}.${var.hosted_zone_name}" : var.hosted_zone_name
  app_domain      = var.environment == "prod" ? local.base_domain : "${var.environment}.${local.base_domain}"
  enable_www      = var.environment == "prod" && var.subdomain == ""
  www_domain      = "www.${local.base_domain}"
  allowed_origins = compact(["https://${local.app_domain}", local.enable_www ? "https://${local.www_domain}" : ""])
}

provider "aws" {
  region = var.aws_region

  default_tags {
    tags = {
      Project     = "JamLine"
      Environment = var.environment
      ManagedBy   = "OpenTofu"
    }
  }
}

# CloudFront ACM certificates and Cost Explorer APIs require us-east-1.
provider "aws" {
  alias  = "us_east_1"
  region = "us-east-1"

  default_tags {
    tags = {
      Project     = "JamLine"
      Environment = var.environment
      ManagedBy   = "OpenTofu"
    }
  }
}
