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
		"~/.cache/ms-playwright", "key: playwright-${{ runner.os }}-${{ hashFiles('web/package-lock.json') }}",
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
