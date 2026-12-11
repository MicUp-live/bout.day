package contracts

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func readInfra(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob("../../infra/*.tf")
	must(t, err)
	out := map[string]string{}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		must(t, err)
		out[filepath.Base(f)] = string(raw)
	}
	return out
}

// Story: secret values never enter OpenTofu state, where a read-only plan role could see them. Every SecureString is
// written out-of-band by `mise run secrets:*`, so infra declares no SecureString parameter and forgets the two it
// used to manage (without destroying them).
func TestInfraKeepsSecretValuesOutOfOpenTofuState(t *testing.T) {
	tf := readInfra(t)
	resource := regexp.MustCompile(`(?s)resource "aws_ssm_parameter" "(\w+)" \{(.*?)\n\}`)
	for file, src := range tf {
		for _, m := range resource.FindAllStringSubmatch(src, -1) {
			if strings.Contains(m[2], `"SecureString"`) {
				t.Fatalf("%s: aws_ssm_parameter.%s is a SecureString; manage it with mise run secrets:* instead", file, m[1])
			}
		}
	}
	for _, name := range []string{"token_key", "origin_verify"} {
		want := regexp.MustCompile(`removed \{\s*from = aws_ssm_parameter\.` + name + `\s*lifecycle \{\s*destroy = false\s*\}\s*\}`)
		if !want.MatchString(tf["secrets.tf"]) {
			t.Fatalf("secrets.tf must forget aws_ssm_parameter.%s with destroy = false", name)
		}
	}
	for _, task := range []string{"status", "generate", "set", "rotate"} {
		if _, err := os.Stat("../../mise-tasks/secrets/" + task); err != nil {
			t.Fatalf("missing task secrets:%s: %v", task, err)
		}
	}
}

// Story: token-key rotation signs out nobody. Every Lambda that loads TOKEN_KEY_PARAM also gets
// PREVIOUS_TOKEN_KEY_PARAM and may read both parameters, because only the previous key keeps pre-rotation tokens valid.
func TestLambdasReceiveAndMayReadThePreviousTokenKey(t *testing.T) {
	lambda := readInfra(t)["lambda.tf"]
	if n := len(regexp.MustCompile(`(?m)^\s+TOKEN_KEY_PARAM\s+=`).FindAllString(lambda, -1)); n != 3 {
		t.Fatalf("api, worker and appsync-auth each set TOKEN_KEY_PARAM, found %d", n)
	}
	if len(regexp.MustCompile(`(?m)^\s+PREVIOUS_TOKEN_KEY_PARAM\s+=`).FindAllString(lambda, -1)) != 3 {
		t.Fatal("every Lambda with TOKEN_KEY_PARAM must also set PREVIOUS_TOKEN_KEY_PARAM")
	}
	if strings.Count(lambda, "resources = local.token_key_arns") != 2 || !strings.Contains(lambda, "concat(local.token_key_arns,") {
		t.Fatal("all three role policies must grant ssm:GetParameter on local.token_key_arns (current and previous key)")
	}
	secrets := readInfra(t)["secrets.tf"]
	for _, want := range []string{`"${local.ssm_prefix}/token-key"`, `"${local.ssm_prefix}/previous-token-key"`, `"${local.ssm_prefix}/origin-verify"`} {
		if !strings.Contains(secrets, want) {
			t.Fatalf("secrets.tf lacks the parameter path %s", want)
		}
	}
}
