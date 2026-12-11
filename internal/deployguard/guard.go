// Package deployguard refuses production plans that delete or replace a stateful resource. DSQL rows, S3 objects,
// queued messages, certificates, signing keys, and AppSync endpoints cannot be recreated by re-applying, so an
// automatic deploy must never destroy them; stateless resources (Lambda code, IAM, routes, functions) may still be
// replaced freely.
package deployguard

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// statefulTypes lose data or identity when deleted. Prefix entries end in "_" and match whole families.
var statefulTypes = []string{
	"aws_acm_certificate",
	"aws_appsync_api",
	"aws_appsync_api_key",
	"aws_cloudfront_distribution",
	"aws_cloudwatch_log_group",
	"aws_db_instance",
	"aws_dsql_cluster",
	"aws_dynamodb_table",
	"aws_rds_cluster",
	"aws_route53_zone",
	"aws_s3_bucket",
	"aws_secretsmanager_secret",
	"aws_sns_topic",
	"aws_sns_topic_subscription",
	"aws_sqs_queue",
	"aws_ssm_parameter",
	"random_id",
	"random_password",
}

var statefulPrefixes = []string{"aws_kms_", "aws_cognito_", "aws_efs_", "aws_backup_"}

// IsStateful reports whether deleting a resource of this type loses data or identity.
func IsStateful(resourceType string) bool {
	if slices.Contains(statefulTypes, resourceType) {
		return true
	}
	for _, p := range statefulPrefixes {
		if strings.HasPrefix(resourceType, p) {
			return true
		}
	}
	return false
}

type Plan struct {
	ResourceChanges []ResourceChange `json:"resource_changes"`
}

type ResourceChange struct {
	Address string `json:"address"`
	Mode    string `json:"mode"`
	Type    string `json:"type"`
	Change  struct {
		Actions []string `json:"actions"`
	} `json:"change"`
}

type Summary struct {
	Counts  map[string]int
	Allowed []string
	Blocked []string
}

func kind(actions []string) string {
	del, create := slices.Contains(actions, "delete"), slices.Contains(actions, "create")
	switch {
	case del && create:
		return "replace"
	case del:
		return "delete"
	case create:
		return "create"
	case slices.Contains(actions, "update"):
		return "update"
	case slices.Contains(actions, "forget"):
		return "forget"
	}
	return ""
}

// Summarize classifies managed resource changes. A "forget" (a `removed` block with destroy = false) drops the
// resource from state without touching the remote object, so it is always allowed and listed for visibility.
func Summarize(p Plan) Summary {
	s := Summary{Counts: map[string]int{"create": 0, "update": 0, "replace": 0, "delete": 0, "forget": 0}}
	for _, c := range p.ResourceChanges {
		if c.Mode != "managed" {
			continue
		}
		k := kind(c.Change.Actions)
		if k == "" {
			continue
		}
		s.Counts[k]++
		line := fmt.Sprintf("%-7s %s", k, c.Address)
		switch {
		case k == "forget":
			s.Allowed = append(s.Allowed, line)
		case (k == "delete" || k == "replace") && IsStateful(c.Type):
			s.Blocked = append(s.Blocked, line)
		case k == "delete" || k == "replace":
			s.Allowed = append(s.Allowed, line)
		}
	}
	return s
}

func (s Summary) Headline() string {
	c := s.Counts
	return fmt.Sprintf("Plan: %d to create, %d to update, %d to replace, %d to delete, %d to forget.",
		c["create"], c["update"], c["replace"], c["delete"], c["forget"])
}

func (s Summary) markdown(override bool) string {
	var b strings.Builder
	b.WriteString("### Production plan guard\n\n" + s.Headline() + "\n\n")
	for _, l := range s.Allowed {
		note := "stateless, allowed"
		if strings.HasPrefix(l, "forget") {
			note = "state only, nothing destroyed, allowed"
		}
		fmt.Fprintf(&b, "- `%s` (%s)\n", l, note)
	}
	for _, l := range s.Blocked {
		fmt.Fprintf(&b, "- **`%s` (stateful)**\n", l)
	}
	switch {
	case len(s.Blocked) > 0 && !override:
		b.WriteString("\n**Blocked:** the plan destroys stateful resources. Nothing was applied.\n")
	case len(s.Blocked) > 0:
		b.WriteString("\n**Override:** ALLOW_DESTRUCTIVE=true; stateful deletions are permitted for this run.\n")
	}
	return b.String()
}

type Config struct {
	PlanJSON         string
	AllowDestructive bool
	// StepSummary is GITHUB_STEP_SUMMARY; empty skips the job summary.
	StepSummary string
	Stdout      io.Writer
	Stderr      io.Writer
}

// Run evaluates the plan and returns the process exit code: 0 to proceed, 1 to stop the deploy.
func Run(cfg Config) int {
	raw, err := os.ReadFile(cfg.PlanJSON)
	if err != nil {
		fmt.Fprintf(cfg.Stderr, "%s is unreadable (%v). Run 'mise run infra:plan' first.\n", cfg.PlanJSON, err)
		return 1
	}
	var p Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		fmt.Fprintf(cfg.Stderr, "%s is not a tofu show -json plan: %v\n", cfg.PlanJSON, err)
		return 1
	}
	s := Summarize(p)
	fmt.Fprintln(cfg.Stdout, s.Headline())
	for _, l := range s.Allowed {
		fmt.Fprintln(cfg.Stdout, "  allowed  "+l)
	}
	for _, l := range s.Blocked {
		fmt.Fprintln(cfg.Stdout, "  STATEFUL "+l)
	}
	if cfg.StepSummary != "" {
		if f, err := os.OpenFile(cfg.StepSummary, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			_, _ = f.WriteString(s.markdown(cfg.AllowDestructive))
			_ = f.Close()
		}
	}
	if len(s.Blocked) == 0 {
		return 0
	}
	if !cfg.AllowDestructive {
		fmt.Fprintln(cfg.Stderr, "\nRefusing to deploy: the plan deletes or replaces the stateful resources listed above.\n"+
			"Nothing was migrated or applied. If this is intended, run the Deploy production workflow manually with\n"+
			`allow_destructive set to "destroy stateful resources".`)
		return 1
	}
	fmt.Fprintln(cfg.Stdout, "\nALLOW_DESTRUCTIVE=true: permitting the stateful deletions above.")
	return 0
}
