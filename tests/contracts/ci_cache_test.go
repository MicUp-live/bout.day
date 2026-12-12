package contracts

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const cacheActionPin = "actions/cache@0057852bfaa89a56745cba8c7296529d2fc39830 # v4.3.0"

func readRepoFile(t *testing.T, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("../..", rel))
	must(t, err)
	return string(raw)
}

// Story: CI and deploy reuse downloaded Go modules, npm packages, the Playwright browser, and OpenTofu providers
// between runs, each cache keyed on the lockfile that pins its contents, and every cache action is pinned by commit.
func TestWorkflowsCacheDependenciesOnTheirLockfiles(t *testing.T) {
	build := readRepoFile(t, ".github/actions/cache-build/action.yml")
	for _, want := range []string{
		"~/go/pkg/mod", "~/.cache/go-build", "key: go-${{ runner.os }}-${{ hashFiles('go.sum') }}",
		"~/.npm", "key: npm-${{ runner.os }}-${{ hashFiles('web/package-lock.json') }}",
		"~/.cache/ms-playwright", "if: inputs.playwright == 'true'", "key: playwright-${{ runner.os }}-${{ hashFiles('web/package-lock.json') }}",
	} {
		if !strings.Contains(build, want) {
			t.Fatalf("cache-build must contain %q", want)
		}
	}
	tofu := readRepoFile(t, ".github/actions/cache-tofu/action.yml")
	for _, want := range []string{
		`echo "TF_PLUGIN_CACHE_DIR=$RUNNER_TEMP/tofu-plugin-cache" >> "$GITHUB_ENV"`,
		"hashFiles('infra/.terraform.lock.hcl', 'infra/domain/.terraform.lock.hcl')",
	} {
		if !strings.Contains(tofu, want) {
			t.Fatalf("cache-tofu must contain %q", want)
		}
	}
	for _, action := range []string{build, tofu} {
		uses := regexp.MustCompile(`uses: (\S+.*)`).FindAllStringSubmatch(action, -1)
		if len(uses) == 0 {
			t.Fatal("a cache action must use actions/cache")
		}
		for _, u := range uses {
			if u[1] != cacheActionPin {
				t.Fatalf("cache actions must be pinned to %q, got %q", cacheActionPin, u[1])
			}
		}
	}
	if strings.Contains(tofu, "TF_PLUGIN_CACHE_MAY_BREAK_DEPENDENCY_LOCK_FILE") {
		t.Fatal("the provider cache must stay checked against the lock file hashes")
	}

	for workflow, jobs := range map[string]map[string][]string{
		".github/workflows/ci.yml": {
			"check": {"cache-build", "cache-tofu"},
			"plan":  {"cache-build", "cache-tofu"},
		},
		".github/workflows/deploy.yml": {
			"verify":     {"cache-build", "cache-tofu"},
			"build-docs": {"cache-build"},
			"deploy":     {"cache-build", "cache-tofu"},
		},
	} {
		bodies := workflowJobs(readRepoFile(t, workflow))
		for job, actions := range jobs {
			body, ok := bodies[job]
			if !ok {
				t.Fatalf("%s has no %s job", workflow, job)
			}
			for _, a := range actions {
				if !strings.Contains(body, "uses: ./.github/actions/"+a+"\n") {
					t.Fatalf("%s job %s must use %s", workflow, job, a)
				}
			}
			if strings.Contains(body, "cache-tofu") && strings.Index(body, "cache-tofu") > strings.Index(body, "run: mise run") {
				t.Fatalf("%s job %s must restore the provider cache before running mise tasks", workflow, job)
			}
		}
	}
}

func workflowJobs(yaml string) map[string]string {
	jobs := map[string]string{}
	_, after, ok := strings.Cut(yaml, "\njobs:\n")
	if !ok {
		return jobs
	}
	heads := regexp.MustCompile(`(?m)^  ([a-z-]+):\n`).FindAllStringSubmatchIndex(after, -1)
	for i, h := range heads {
		end := len(after)
		if i+1 < len(heads) {
			end = heads[i+1][0]
		}
		jobs[after[h[2]:h[3]]] = after[h[1]:end]
	}
	return jobs
}

// Story: a pull request, and a push to main, run every gate and the Playwright vignettes once each; jobs that never
// drive a browser neither restore the Playwright cache nor download Chromium, and the infrastructure plan starts
// beside the checks instead of waiting for them.
func TestWorkflowsRunVignettesOnceAndSkipBrowserWhereUnused(t *testing.T) {
	ci := workflowJobs(readRepoFile(t, ".github/workflows/ci.yml"))
	deploy := workflowJobs(readRepoFile(t, ".github/workflows/deploy.yml"))
	hasNeeds := regexp.MustCompile(`(?m)^    needs:`)

	if !strings.Contains(ci["check"], "run: mise run ci\n") {
		t.Fatal("the PR check job must run the full ci task, vignettes included")
	}
	if hasNeeds.MatchString(ci["plan"]) {
		t.Fatal("the plan job must not wait on check; the plan role's own gates are the only ones it needs")
	}

	if hasNeeds.MatchString(deploy["build-docs"]) {
		t.Fatal("build-docs must run beside verify, not after it")
	}
	if !strings.Contains(deploy["deploy"], "needs: [verify, build-docs]") {
		t.Fatal("deploy must wait for both verify and build-docs")
	}
	if !strings.Contains(deploy["build-docs"], "run: mise run docs:walkthroughs\n") {
		t.Fatal("build-docs must run the vignettes through docs:walkthroughs")
	}
	for _, job := range []string{"verify", "deploy"} {
		for _, vignettes := range []string{"mise run ci\n", "docs:walkthroughs", "web:vignettes", "web:e2e"} {
			if strings.Contains(deploy[job], vignettes) {
				t.Fatalf("only build-docs may run the vignettes in deploy.yml; %s runs %q", job, vignettes)
			}
		}
	}
	for _, gate := range []string{"run: mise run check\n", "run: mise run lint:security\n"} {
		if !strings.Contains(deploy["verify"], gate) {
			t.Fatalf("verify must keep %q so dropping the vignettes drops no other gate", gate)
		}
	}

	const skipBrowserCache = "uses: ./.github/actions/cache-build\n        with:\n          playwright: \"false\"\n"
	for name, body := range map[string]string{"ci plan": ci["plan"], "deploy verify": deploy["verify"], "deploy deploy": deploy["deploy"]} {
		if !strings.Contains(body, skipBrowserCache) {
			t.Fatalf("%s never runs Playwright and must skip its cache", name)
		}
	}
	for name, body := range map[string]string{"ci check": ci["check"], "deploy build-docs": deploy["build-docs"]} {
		if strings.Contains(body, "playwright:") {
			t.Fatalf("%s runs the vignettes and must keep the Playwright cache", name)
		}
	}
	if !strings.Contains(deploy["verify"], "JAMLINE_SKIP_BROWSER: \"1\"") {
		t.Fatal("verify must prepare dependencies without downloading Chromium")
	}
}
