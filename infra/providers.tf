provider "aws" {
  region = var.aws_region

  default_tags {
    tags = {
      service = "jamline"
    }
  }
}

# Route 53 Domains and CloudFront ACM certificates require us-east-1.
provider "aws" {
  alias  = "us_east_1"
  region = "us-east-1"

  default_tags {
    tags = {
      service = "jamline"
    }
  }
}
