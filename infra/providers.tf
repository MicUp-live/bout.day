locals {
  name_prefix     = "jamline-${var.environment}"
  app_domain      = var.environment == "prod" ? var.domain_name : "${var.environment}.${var.domain_name}"
  www_domain      = "www.${var.domain_name}"
  allowed_origins = compact(["https://${local.app_domain}", var.environment == "prod" ? "https://${local.www_domain}" : ""])
}

provider "aws" {
  region = var.aws_region

  default_tags {
    tags = {
      service     = "jamline"
      environment = var.environment
      managed_by  = "opentofu"
    }
  }
}

# CloudFront ACM certificates and Cost Explorer APIs require us-east-1.
provider "aws" {
  alias  = "us_east_1"
  region = "us-east-1"

  default_tags {
    tags = {
      service     = "jamline"
      environment = var.environment
      managed_by  = "opentofu"
    }
  }
}
