# AGENTS.md — bout.day (MicUp-live/jamline)

## Stack
Go 1.26 (ARM64 Lambda) | Vite+Preact+Signals | Aurora DSQL (PG16 local) | AppSync Events | OpenTofu

## Hard Rules
- internal/engine: zero external deps. Anchor clocks only; never tick clocks server-side.
- Engine/rules/StatsBook: reference CRG ScoreBoard (https://github.com/rollerderby/scoreboard) source and tests, porting core cases into tests/contracts/ and noting intentional deltas in tests or why-comments. Confirm suspected CRG bugs in their code before filing upstream issues.
- cmd/local (offline executable) is optional post-v1. If built, keep it portable across Linux, macOS, and Windows and smoke-test offline startup on each OS before shipping it.
- Secrets live only in SSM SecureStrings written by `mise run secrets:*` (status, generate, set, rotate). Never put a secret value in OpenTofu resources, Lambda env vars, logs, or argv; never print them.
- Comments: ONLY non-obvious "why" (concurrency, fencing, browser quirks). Zero "what" comments.
- Docs/Prompts: terse imperative bullets only. Zero fluff.
- No governing-body hardcoding; use ruleset config + bouts.sanctioning_body.
- Rules flexibility: officials enforce sport rules; JamLine records what officials decided. Enforce strict data-integrity invariants in `internal/engine` (non-negative clocks, valid IDs, atomic undo, role leases), but prefer configurable `Ruleset` defaults and soft UI cues/overrides over hard server rejections for sport-rule timing/eligibility so future rule changes and non-standard bouts never lock out NSOs.
- Partial staffing: never gate one NSO station on another (PBT uses PT calls as read-only cues only; PT supports `?` Unknown codes for fast self-resolution); keep HNSO Master Control composable and URL-persisted (`?view=master&panels=...`) for single-laptop or multi-monitor operation.
- NSO routes (/nso/*): strictly ad-free.
- Frontend: follow Chrome Modern Web Guidance (cqi, <dialog>, popover, native JS); avoid @scope and use :where(...) nesting instead so iPadOS 15.4+ and Chromium 100+ tablets stay supported.
- UI Walkthroughs: generate Desktop/Tablet/Phone screenshots and per-role device guides in `web/public/docs/help/` via `mise run docs:walkthroughs` (0 QA/overflow findings; gitignored artifact; publish via `mise run docs:publish`).

## Testing (Pets vs. Cattle)
- TDD unit tests = cattle: write *_local_test.go / *.local.test.js locally; NEVER commit/push.
- Contract tests = pets: commit 1:1 user-story specs in tests/contracts/ & chained story-string vignettes in scripts/vignettes/ (Playwright; `mise run web:vignettes`).
- Schema/API/AppSync changes require matching contract test updates in same commit.

## Pre-Commit Gate
- Run `mise install` and `mise exec -- lefthook install` after cloning.
- Run `mise run check` (Go lint, shellcheck, actionlint, tests, OpenTofu validate, legacy-scan) to invoke the same checks as the Lefthook pre-commit hook.
- Run `mise run db:up` first; skip database stories only with `JAMLINE_SKIP_DB_TESTS=1`.
- Lefthook also runs `mise run lint:sonar` on staged files: secrets block, quality findings warn. Resolve actionable findings; never `--no-verify`.

## Commits
- Review the changes and resolve actionable findings before proposing a commit.
- Construct Conventional Commits with `mise exec -- convco commit`.

## Releases
- Wait until the product is complete before creating a release tag or publishing a release.
- Use `mise exec -- convco version --bump --print-prefix` to calculate the `v`-prefixed release tag.
- Generate release notes from Conventional Commits with `mise exec -- convco changelog`.
