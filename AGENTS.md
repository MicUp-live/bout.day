# AGENTS.md — JamLine (jamline.app)

## Stack
Go 1.26 (ARM64 Lambda) | Vite+Preact+Signals | Aurora DSQL (PG16 local) | AppSync Events | OpenTofu

## Hard Rules
- internal/engine: zero external deps. Anchor clocks only; never tick clocks server-side.
- Comments: ONLY non-obvious "why" (concurrency, fencing, browser quirks). Zero "what" comments.
- Docs/Prompts: terse imperative bullets only. Zero fluff.
- No governing-body hardcoding; use ruleset config + bouts.sanctioning_body.
- NSO routes (/nso/*): strictly ad-free.
- Frontend: follow Chrome Modern Web Guidance (@scope, cqi, <dialog>, popover, native JS).

## Testing (Pets vs. Cattle)
- TDD unit tests = cattle: write *_local_test.go / *.local.test.js locally; NEVER commit/push.
- Contract tests = pets: commit 1:1 user-story specs in tests/contracts/ & chained story-string vignettes in tests/vignettes/.
- Schema/API/AppSync changes require matching contract test updates in same commit.

## Pre-Commit Gate
mise run check   # runs test:contracts, infra:validate, web:legacy-scan, web:e2e

## Commits
- Construct Conventional Commits with `mise exec -- convco commit`.
