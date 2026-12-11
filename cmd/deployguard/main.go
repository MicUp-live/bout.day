// Command deployguard fails when the saved production plan (infra/tfplan.json) deletes or replaces a stateful
// resource; ALLOW_DESTRUCTIVE=true is the deliberate override.
package main

import (
	"os"
	"strings"

	"jamline/internal/deployguard"
)

func main() {
	plan := os.Getenv("TFPLAN_JSON")
	if plan == "" {
		plan = "infra/tfplan.json"
	}
	os.Exit(deployguard.Run(deployguard.Config{
		PlanJSON:         plan,
		AllowDestructive: strings.EqualFold(strings.TrimSpace(os.Getenv("ALLOW_DESTRUCTIVE")), "true"),
		StepSummary:      os.Getenv("GITHUB_STEP_SUMMARY"),
		Stdout:           os.Stdout,
		Stderr:           os.Stderr,
	}))
}
