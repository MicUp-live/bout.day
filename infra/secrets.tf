# SecureString secrets live only in SSM, written out-of-band by `mise run secrets:*`. OpenTofu never holds the
# values of token-key, previous-token-key or origin-verify: a value in a resource ends up in state (and every old
# state version), where a plan role could read it. Lambdas get the parameter names as env vars and read them at cold
# start. Standard SecureStrings cost $0/mo.
#
# One secret value is still in state by design: var.origin_verify_secret is the X-Origin-Verify custom header on the
# CloudFront API origin (cloudfront.tf), so the distribution's state and its GetDistribution config carry it. It is
# already a repo-level GitHub secret (TF_VAR_ORIGIN_VERIFY_SECRET), so anyone who can run a branch workflow can read
# it; it only keeps direct execute-api calls out and signs no sessions. Keep it equal to the origin-verify parameter.
#
# `removed` with destroy = false makes OpenTofu forget the two parameters it used to manage without deleting them,
# so the live values keep working across the apply that drops them from state.
removed {
  from = aws_ssm_parameter.token_key

  lifecycle {
    destroy = false
  }
}

removed {
  from = aws_ssm_parameter.origin_verify

  lifecycle {
    destroy = false
  }
}

locals {
  ssm_prefix = "/${var.environment}/jamline"

  # HMAC key for role tokens and Head NSO session cookies. previous_token_key still verifies tokens signed before
  # the last rotation; it is optional and absent until the first `secrets:rotate token-key`.
  token_key_param          = "${local.ssm_prefix}/token-key"
  previous_token_key_param = "${local.ssm_prefix}/previous-token-key"
  # Shared X-Origin-Verify value: CloudFront sends var.origin_verify_secret and the API Lambda compares it with this
  # parameter, so the two must always match (see mise-tasks/secrets/set).
  origin_verify_param = "${local.ssm_prefix}/origin-verify"

  ssm_arn_prefix = "arn:aws:ssm:${var.aws_region}:${data.aws_caller_identity.current.account_id}:parameter"
  token_key_arns = [
    "${local.ssm_arn_prefix}${local.token_key_param}",
    "${local.ssm_arn_prefix}${local.previous_token_key_param}",
  ]
  origin_verify_arn = "${local.ssm_arn_prefix}${local.origin_verify_param}"
}
