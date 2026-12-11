#!/usr/bin/env bash
# Shared helpers for the `mise run secrets:*` tasks.
#
# Secret values only travel through pipes and shell variables: stdin ->
# `aws ssm put-parameter --value file:///dev/stdin`. They are never argv
# elements (visible in `ps` and shell history), never written to disk, and never
# printed. Only names and metadata (type, version, last-modified) are shown.
#
# Environment overrides:
#   JAMLINE_ENV         OpenTofu `environment` (default: prod)
#   JAMLINE_SSM_PREFIX  parameter prefix (default: /$JAMLINE_ENV/jamline)
#   JAMLINE_FUNCTION_PREFIX  Lambda name prefix (default: jamline-$JAMLINE_ENV)
#   AWS_REGION / AWS_PROFILE  usual AWS CLI settings

JAMLINE_ENV="${JAMLINE_ENV:-prod}"
JAMLINE_SSM_PREFIX="${JAMLINE_SSM_PREFIX:-/${JAMLINE_ENV}/jamline}"
JAMLINE_FUNCTION_PREFIX="${JAMLINE_FUNCTION_PREFIX:-jamline-${JAMLINE_ENV}}"
export AWS_REGION="${AWS_REGION:-us-east-2}"

# Secrets managed here: short name -> minimum length. Keep in sync with
# infra/secrets.tf (parameter paths) and wiring.loadSecrets (minKeyBytes = 32).
declare -A SECRET_MIN_LENGTH=(
  [token-key]=32
  [origin-verify]=32
)
# Written by secrets:rotate only; optional (the Lambdas only warn when absent).
# shellcheck disable=SC2034  # used by the tasks that source this file
PREVIOUS_TOKEN_KEY=previous-token-key

declare -A SECRET_DESCRIPTION=(
  [token-key]="HMAC key for JamLine role tokens and Head NSO session cookies"
  [previous-token-key]="Retired token-key that still verifies tokens signed before the last rotation"
  [origin-verify]="Shared X-Origin-Verify header value enforced between CloudFront and API Gateway"
)

secret_names() {
  printf '%s\n' "${!SECRET_MIN_LENGTH[@]}" | sort
}

die() {
  echo "error: $*" >&2
  exit 1
}

require_secret_name() {
  local name=${1:-}
  [[ -n "${name}" ]] || die "missing secret name (known: $(secret_names | paste -sd, -))"
  [[ -n "${SECRET_MIN_LENGTH[${name}]+x}" ]] || die "unknown secret '${name}' (known: $(secret_names | paste -sd, -))"
}

param_path() {
  echo "${JAMLINE_SSM_PREFIX}/$1"
}

# Prints the current version of a parameter, or nothing when it is missing.
# DescribeParameters never returns values.
param_version() {
  local path=$1
  aws ssm describe-parameters \
    --parameter-filters "Key=Name,Option=Equals,Values=${path}" \
    --query 'Parameters[0].Version' --output text 2>/dev/null | grep -v '^None$' || true
}

# Passes a value on stdin through unchanged (minus one trailing newline), or
# fails without echoing it when it is shorter than MIN_LENGTH characters.
# Usage: <value-on-stdin> | check_value MIN_LENGTH | put_parameter_from_stdin NAME OVERWRITE
check_value() {
  local min=$1 value
  IFS= read -rd '' value || true
  value=${value%$'\n'}
  if ((${#value} < min)); then
    echo "error: value is shorter than ${min} characters; nothing was written" >&2
    return 1
  fi
  printf '%s' "${value}"
}

# Writes stdin to the SecureString parameter NAME (default aws/ssm key,
# Standard tier). `--value file:///dev/stdin` makes the CLI read the value from
# the pipe, so it is never an argv element.
put_parameter_from_stdin() {
  local name=$1 overwrite=$2 overwrite_arg=--no-overwrite value
  [[ "${overwrite}" == "true" ]] && overwrite_arg=--overwrite
  # An empty value means an upstream step already failed and reported why.
  value=$(cat)
  if [[ -z "${value}" ]]; then
    echo "error: no value to write; ${name} was not changed" >&2
    return 1
  fi
  printf '%s' "${value}" | aws ssm put-parameter --name "${name}" --type SecureString --tier Standard \
    --description "${SECRET_DESCRIPTION[${name##*/}]:-jamline secret}" \
    "${overwrite_arg}" --value file:///dev/stdin --query Version --output text
}

# Refuses to replace an existing parameter unless --force was given.
# Echoes the overwrite flag (true|false) for put_parameter_from_stdin.
overwrite_flag() {
  local path=$1 force=$2 version
  version=$(param_version "${path}")
  if [[ -n "${version}" && "${force}" != "true" ]]; then
    die "${path} already exists (version ${version}). Re-run with --force to replace it."
  fi
  if [[ -n "${version}" ]]; then echo true; else echo false; fi
}

# Prints 48 URL-safe characters from 36 random bytes.
random_secret() {
  head -c 36 /dev/urandom | base64 -w0 | tr '+/' '-_'
}
