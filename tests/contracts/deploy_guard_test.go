package contracts

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"jamline/internal/deployguard"
)

type planChange struct {
	address string
	actions []string
	mode    string
}

func guardPlan(t *testing.T, changes ...planChange) string {
	t.Helper()
	rc := make([]map[string]any, 0, len(changes))
	for _, c := range changes {
		mode := c.mode
		if mode == "" {
			mode = "managed"
		}
		rc = append(rc, map[string]any{
			"address": c.address, "mode": mode, "type": strings.SplitN(c.address, ".", 2)[0],
			"change": map[string]any{"actions": c.actions},
		})
	}
	raw, err := json.Marshal(map[string]any{"format_version": "1.2", "resource_changes": rc})
	must(t, err)
	path := filepath.Join(t.TempDir(), "tfplan.json")
	must(t, os.WriteFile(path, raw, 0o600))
	return path
}

func runGuard(t *testing.T, plan string, allow bool) (int, string, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	summary := filepath.Join(t.TempDir(), "summary.md")
	code := deployguard.Run(deployguard.Config{PlanJSON: plan, AllowDestructive: allow, StepSummary: summary, Stdout: &out, Stderr: &errOut})
	md, _ := os.ReadFile(summary)
	return code, out.String(), errOut.String(), string(md)
}

// Story: every merge to main deploys automatically, so a routine plan (Lambda code updates, a new route, a replaced
// CloudFront function) passes the guard and its counts land in the job summary.
func TestDeployGuardAllowsRoutinePlans(t *testing.T) {
	code, out, _, md := runGuard(t, guardPlan(t,
		planChange{address: "aws_lambda_function.api", actions: []string{"update"}},
		planChange{address: "aws_apigatewayv2_route.bouts", actions: []string{"create"}},
		planChange{address: "aws_cloudfront_function.spa_rewrite", actions: []string{"delete", "create"}},
		planChange{address: "aws_iam_policy_document.api", actions: []string{"delete"}, mode: "data"},
		planChange{address: "aws_s3_bucket.site", actions: []string{"no-op"}},
	), false)
	if code != 0 || !strings.Contains(out, "Plan: 1 to create, 1 to update, 1 to replace, 0 to delete, 0 to forget.") ||
		!strings.Contains(out, "allowed  replace aws_cloudfront_function.spa_rewrite") || strings.Contains(out, "STATEFUL") {
		t.Fatalf("routine plan should pass: code %d\n%s", code, out)
	}
	if !strings.Contains(md, "### Production plan guard") || strings.Contains(md, "Blocked") {
		t.Fatalf("job summary: %s", md)
	}
}

// Story: a plan that would delete or replace bout data, uploads, the StatsBook queue, signing keys, the certificate,
// or the AppSync endpoint stops the deploy before anything is migrated or applied, whatever order tofu lists actions.
func TestDeployGuardBlocksStatefulDeletesAndReplaces(t *testing.T) {
	for _, tc := range []planChange{
		{address: "aws_dsql_cluster.jamline", actions: []string{"delete"}},
		{address: "aws_s3_bucket.statsbooks", actions: []string{"delete", "create"}},
		{address: "aws_sqs_queue.statsbook", actions: []string{"create", "delete"}},
		{address: "aws_ssm_parameter.token_key", actions: []string{"delete"}},
		{address: "aws_acm_certificate.app", actions: []string{"delete", "create"}},
		{address: "aws_appsync_api.jamline", actions: []string{"delete", "create"}},
		{address: "aws_cloudfront_distribution.jamline", actions: []string{"delete"}},
		{address: "aws_kms_key.any", actions: []string{"delete"}},
	} {
		t.Run(tc.address, func(t *testing.T) {
			code, out, errOut, md := runGuard(t, guardPlan(t, tc), false)
			if code != 1 || !strings.Contains(out, "STATEFUL ") || !strings.Contains(out, tc.address) ||
				!strings.Contains(errOut, "Refusing to deploy") || !strings.Contains(md, "**Blocked:**") {
				t.Fatalf("want blocked: code %d\n%s\n%s", code, out, errOut)
			}
		})
	}
}

// Story: moving a secret out of OpenTofu uses a `removed { lifecycle { destroy = false } }` block, which plans
// "forget": the remote parameter survives, so the guard allows it and lists it, but a forget never hides a real delete.
func TestDeployGuardAllowsForgetButNotAlongsideAStatefulDelete(t *testing.T) {
	code, out, _, md := runGuard(t, guardPlan(t,
		planChange{address: "aws_ssm_parameter.origin_verify", actions: []string{"forget"}},
		planChange{address: "aws_s3_bucket.site", actions: []string{"forget"}},
	), false)
	if code != 0 || !strings.Contains(out, "0 to delete, 2 to forget") ||
		!strings.Contains(out, "allowed  forget  aws_ssm_parameter.origin_verify") || !strings.Contains(md, "state only, nothing destroyed") {
		t.Fatalf("forget should pass: code %d\n%s", code, out)
	}

	code, out, _, _ = runGuard(t, guardPlan(t,
		planChange{address: "aws_ssm_parameter.origin_verify", actions: []string{"forget"}},
		planChange{address: "aws_ssm_parameter.token_key", actions: []string{"delete"}},
	), false)
	if code != 1 || !strings.Contains(out, "STATEFUL delete  aws_ssm_parameter.token_key") {
		t.Fatalf("forget must not mask a stateful delete: code %d\n%s", code, out)
	}
}

// Story: a deliberate destructive change runs only from a manual dispatch whose confirmation sets ALLOW_DESTRUCTIVE;
// the override is announced in the log and the job summary.
func TestDeployGuardOverridePermitsStatefulDeletes(t *testing.T) {
	code, out, _, md := runGuard(t, guardPlan(t, planChange{address: "aws_s3_bucket.site", actions: []string{"delete"}}), true)
	if code != 0 || !strings.Contains(out, "ALLOW_DESTRUCTIVE=true") || !strings.Contains(md, "**Override:**") {
		t.Fatalf("override should pass: code %d\n%s\n%s", code, out, md)
	}
}

// Story: the deploy pipeline runs `mise run deploy:guard`; a missing or garbled plan fails the command rather than
// letting an unchecked apply through, and the env override is read only when it says true.
func TestDeployGuardCommandExitCodes(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "deployguard")
	build := exec.Command("go", "build", "-o", bin, "jamline/cmd/deployguard")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build deployguard: %v\n%s", err, out)
	}
	garbled := filepath.Join(t.TempDir(), "tfplan.json")
	must(t, os.WriteFile(garbled, []byte("not json"), 0o600))
	stateful := guardPlan(t, planChange{address: "aws_dsql_cluster.jamline", actions: []string{"delete"}})
	for _, tc := range []struct {
		name, plan, allow string
		want              int
	}{
		{"missing plan", filepath.Join(t.TempDir(), "absent.json"), "", 1},
		{"garbled plan", garbled, "", 1},
		{"stateful delete", stateful, "", 1},
		{"override not true", stateful, "yes", 1},
		{"override", stateful, " TRUE ", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(bin)
			cmd.Env = append(os.Environ(), "TFPLAN_JSON="+tc.plan, "ALLOW_DESTRUCTIVE="+tc.allow, "GITHUB_STEP_SUMMARY=")
			err := cmd.Run()
			got := 0
			if exitErr, ok := err.(*exec.ExitError); ok {
				got = exitErr.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("exit %d, want %d", got, tc.want)
			}
		})
	}
}
