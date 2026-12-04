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

# Route 53 Domains requires us-east-1.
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
