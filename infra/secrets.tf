# Standard SecureString parameters cost $0/mo (vs. $0.40/secret/mo in Secrets Manager).
# Rotate token_key (>=32 random bytes) out-of-band before deploying; the Lambdas refuse to start on the placeholder.
resource "aws_ssm_parameter" "token_key" {
  name        = "/${var.environment}/jamline/token-key"
  description = "HMAC key for JamLine role tokens and Head NSO session cookies (set out-of-band)"
  type        = "SecureString"
  tier        = "Standard"
  value       = "PLACEHOLDER_ROTATE_VIA_SSM_BEFORE_DEPLOY"

  lifecycle {
    ignore_changes = [value]
  }
}

resource "aws_ssm_parameter" "origin_verify" {
  name        = "/${var.environment}/jamline/origin-verify"
  description = "Shared X-Origin-Verify header value enforced between CloudFront and API Gateway"
  type        = "SecureString"
  tier        = "Standard"
  value       = var.origin_verify_secret
}
