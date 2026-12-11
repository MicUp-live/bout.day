package contracts

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Story: the monthly workflow publishes cost.json into the site bucket next to the SPA, so a deploy's `s3 sync --delete`
// must skip it, and CloudFront must serve it as a static file instead of rewriting it to the app shell.
func TestCostJSONSurvivesDeploysAndIsServedStatically(t *testing.T) {
	deploy, err := os.ReadFile("../../mise-tasks/infra/deploy")
	must(t, err)
	var sync string
	for _, line := range strings.Split(string(deploy), "\n") {
		if strings.Contains(line, "aws s3 sync") && strings.Contains(line, "--delete") {
			sync = line
		}
	}
	if !strings.Contains(sync, `--exclude "cost.json"`) || !strings.Contains(sync, `--exclude "sponsors/*"`) {
		t.Fatalf("the SPA sync must exclude cost.json and sponsors/* from --delete, got %q", sync)
	}

	raw, err := os.ReadFile("../../infra/cloudfront.tf")
	must(t, err)
	static := regexp.MustCompile(`if \(/\\/\[\^\\/\]\+\\\.\(([^)]*)\)\$/i\.test\(uri\)\)`).FindSubmatch(raw)
	if static == nil || !slices.Contains(strings.Split(string(static[1]), "|"), "json") {
		t.Fatalf("CloudFront rewrite must pass .json files through, got %q", static)
	}
}

// Story: the homepage's static markup carries the cost fallback and every maintainer league link, so crawlers and
// no-JavaScript visitors see the same community section the app renders.
func TestHomepageMarkupListsEveryMaintainerLeague(t *testing.T) {
	page, err := os.ReadFile("../../web/index.html")
	must(t, err)
	leagues, err := os.ReadFile("../../web/src/state/maintainerLeagues.js")
	must(t, err)
	urls := regexp.MustCompile(`url: '([^']+)'`).FindAllStringSubmatch(string(leagues), -1)
	if len(urls) == 0 {
		t.Fatal("maintainerLeagues.js lists no league links")
	}
	for _, u := range urls {
		if !strings.Contains(string(page), `href="`+u[1]+`" target="_blank" rel="noopener noreferrer"`) {
			t.Fatalf("web/index.html must link %s with target=_blank and rel=noopener noreferrer", u[1])
		}
	}
	if !strings.Contains(string(page), "Runs serverless for ~$5/month") {
		t.Fatal("web/index.html must carry the static cost fallback")
	}
}

// Story: promotional credits net out of UnblendedCost, so the monthly hosting-cost query keeps the Project=JamLine tag
// filter and excludes Credit and Refund records, reporting what hosting costs before credits.
func TestCostQueryReportsCostBeforeCredits(t *testing.T) {
	raw, err := os.ReadFile("../../mise-tasks/infra/update-cost")
	must(t, err)
	want := `{"And":[{"Tags":{"Key":"Project","Values":["JamLine"]}},{"Not":{"Dimensions":{"Key":"RECORD_TYPE","Values":["Credit","Refund"]}}}]}`
	if !strings.Contains(string(raw), want) {
		t.Fatalf("mise-tasks/infra/update-cost must query Cost Explorer with filter %s", want)
	}
}
