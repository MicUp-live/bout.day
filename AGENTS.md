# AGENTS.md — JamLine (jamline.app)

## Stack
Go 1.26 (ARM64 Lambda) | Vite+Preact+Signals | Aurora DSQL (PG16 local) | AppSync Events | OpenTofu

## Hard Rules
- internal/engine: zero external deps. Anchor clocks only; never tick clocks server-side.
- Engine/rules/StatsBook: implement against CRG ScoreBoard (https://github.com/rollerderby/scoreboard) source and tests. Port cases into tests/contracts/. Note any delta from CRG in the test or a why-comment; do not treat a test-only shortcut as CRG behavior. Confirm a suspected CRG bug in their code before considering an upstream issue. Where CRG diverges from the WFTDA rules, follow the rules and label the delta; never require CRG parity over the rules.
- cmd/local (offline executable) is optional post-v1. If built, keep it portable across Linux, macOS, and Windows and smoke-test offline startup on each OS before shipping it.
- Comments: ONLY non-obvious "why" (concurrency, fencing, browser quirks). Zero "what" comments.
- Docs/Prompts: terse imperative bullets only. Zero fluff.
- No governing-body hardcoding; use ruleset config + bouts.sanctioning_body.
- Rules flexibility: officials enforce sport rules; JamLine records what officials decided. Enforce strict data-integrity invariants in `internal/engine` (non-negative clocks, valid IDs, atomic undo, role leases), but prefer configurable `Ruleset` defaults and soft UI cues/overrides over hard server rejections for sport-rule timing/eligibility so future rule changes and non-standard bouts never lock out NSOs.
- NSO routes (/nso/*): strictly ad-free.
- Frontend: follow Chrome Modern Web Guidance (@scope, cqi, <dialog>, popover, native JS).
- UI Walkthroughs: inspect committed screenshots in web/public/docs/help/ to review live UI; regenerate via mise run docs:walkthroughs after UI changes.

## Testing (Pets vs. Cattle)
- TDD unit tests = cattle: write *_local_test.go / *.local.test.js locally; NEVER commit/push.
- Contract tests = pets: commit 1:1 user-story specs in tests/contracts/ & chained story-string vignettes in scripts/vignettes/ (Playwright; `mise run web:vignettes`).
- Schema/API/AppSync changes require matching contract test updates in same commit.

## Pre-Commit Gate
- Run `mise install` and `mise exec -- lefthook install` after cloning.
- Run `mise run check` to invoke the same checks as the Lefthook pre-commit hook.
- Run `mise run db:up` first; skip database stories only with `JAMLINE_SKIP_DB_TESTS=1`.

## Commits
- Review the changes and resolve actionable findings before proposing a commit.
- Construct Conventional Commits with `mise exec -- convco commit`.

## Releases
- Wait until the product is complete before creating a release tag or publishing a release.
- Use `mise exec -- convco version --bump --print-prefix` to calculate the `v`-prefixed release tag.
- Generate release notes from Conventional Commits with `mise exec -- convco changelog`.
