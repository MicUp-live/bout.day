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

# Route 53 Domains requires us-east-1.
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
