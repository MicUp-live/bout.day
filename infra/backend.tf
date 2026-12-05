# Shared production state bucket managed by the account bootstrap repo.
terraform {
  backend "s3" {
    bucket       = "micup-live-production-tfstate-223662764170"
    key          = "micup-live/jamline/production.tfstate"
    region       = "us-east-2"
    encrypt      = true
    use_lockfile = true
  }
}
