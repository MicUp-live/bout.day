# Cost-Abuse Lockdown Tasks

Stay on standard Pay-As-You-Go CloudFront (10M req + 1 TB/mo Always Free Tier).
CloudFront Flat-Rate Free Plan is incompatible with `infra/cloudfront.tf` (no custom `public_2s`/`spa_html` cache policies, no `PriceClass_100`, 1M req / 100 GB cap, dedicated WAF/OpenTofu drift).
Keep `appsync-auth` `authorizer_result_ttl_in_seconds = 0`: the Lambda authorizes both `EVENT_CONNECT` (no channel) and `EVENT_SUBSCRIBE` (channel-bound), so caching by token would allow cross-bout subscription bypass.

## Batch 1 — Infra Cost Guardrails (`infra/`, `tests/contracts/`) [done, PR #30]
- [x] Lower `aws_apigatewayv2_stage.default` `default_route_settings` (`200/400` -> `40/80`) and add explicit throttles for `POST /api/sponsors/upload-url` (`5/10`) and `GET /api/time` (`20/40`).
- [x] Drop API Gateway `access_log_settings` (stops `$0.50/GB` CloudWatch vended-log amplification during floods) and forget `aws_cloudwatch_log_group.apigateway` from state without destroying it (`deployguard`-safe).
- [x] Cache CloudFront `400/404/405/414/416` responses for `5s` while keeping `403/5xx` at `0s`.
- [x] Add 5-minute CloudWatch spike alarms (`api` Lambda `Invocations > 5000`, API Gateway `Count > 10000`) on the existing SNS alerts topic (7 total alarms, stays inside 10-alarm free tier).
- [x] Set `activate_cost_allocation_tag = true` in `infra/prod.tfvars`.
- [x] Checked `aws lambda get-account-settings`: account is already hard-capped at `ConcurrentExecutions = 10`; leave `reserved_concurrent_executions` unset.

## Batch 2 — Go Backend Quotas & Abuse Fixes (`internal/service/`, `internal/awsapi/`) [done, PR #31]
- [x] Add per-owner caps on `CreateTeam` (50), `UpsertSponsor` (30), and `SponsorUploadURL` (15 presigned uploads per 10 minutes per owner) in `internal/service/owner.go`.
- [x] Replace `clear(p.bouts)` in `pinTracker` (`internal/service/rolelocks.go`) with oldest-unlocked-first eviction so flooding 1,024+ fake keys cannot wipe active PIN or recovery lockouts.
- [x] Reuse a shared `defaultHTTPClient` in `internal/awsapi/client.go` instead of allocating a new `*http.Client` per call when `c.HTTP == nil`.
- [ ] Optional future follow-up: stage sponsor uploads under a 24h-expiring S3 prefix with server-side copy on `UpsertSponsor` if orphaned uploads ever become noticeable.

## Batch 3 — Frontend Polling Cuts (`web/src/`) [done, PR #32]
- [x] `web/src/pages/HnsoConsole.jsx`: gate polling on `!document.hidden`, drop redundant `ctx.refresh()` (`GET /nso-snapshot`) on background ticks, back off `/role-locks` poll to 8s, and refresh immediately on `visibilitychange`.
- [x] `web/src/pages/BoutView.jsx` & `web/src/state/clockSync.js`: seed spectator clock offset from `PublicSnapshot.server_now_ms` (0 `/api/time` calls on fan loads; keep `syncClock()` for venue/OBS displays).

# Bout-Night Bugs

## Batch 1 — Live Officiating & OBS Fixes (`web/src/`, `internal/engine/`, `internal/service/`, `tests/contracts/`, `scripts/vignettes/`) [done]
- [x] OBS 28–30 CEF 103 overlay transparency: set `document.documentElement.dataset.mode` in `web/src/pages/BoutView.jsx` and replace `:has([data-mode=...])` root/body selectors in `web/src/styles/tokens.css`.
- [x] SBO clock edit soft keyboard: switch `inputMode="numeric"` to `inputMode="text"` in `web/src/pages/nso/Sbo.jsx` so `:` is available on iPadOS/Android keypads.
- [x] Penalty watermark clamping: stop advancing `g.lastCommandMs` on `RecordPenalty`, `EditPenalty`, and `RemovePenalty` in `internal/engine/penalty.go` so PT taps never clamp delayed SBO clock taps.
- [x] Optimistic star pass: handle `record_star_pass` in `web/src/state/optimisticReducer.js` matching `engine.Game.RecordStarPass`.
- [x] Co-HNSO sponsor ownership: validate and write bout sponsors against `bout.OwnerID` in `UpdateBout` and `SetBoutSponsors` (`internal/service/owner.go`).

## Batch 2 — Scorekeeper Trip Correction and StatsBook Export [done]

- [x] Correct recorded trips and prior jams from the Scorekeeper console.
- [x] Export Penalty Box trips, ruleset-specific foul-outs, and expulsions.
- [x] Serve StatsBook downloads with the generated workbook filename.

## Batch 3 — Offline & NSO Console Reliability [done]

- [x] Offline reload resilience: 3s `AbortController` timeout on SW `refreshShell`, precache built `/assets/*` into `dist/sw.js` (`jamline-shell-v6`), `localStorage` NSO station snapshot cache for offline reload into `ready` + outbox, and `'online'` recovery in `Station.jsx` and `BoutView.jsx`.
- [x] Lineup Tracker hydration & prior-jam editing: hydrate `Plt.jsx` from `nso.lineups`, keep picks on save, cap skaters/blockers at 5/4 in UI, add Jam `N-1` editing + 1-tap "Copy prev jam" (excluding ineligible skaters), and refresh `nso` on `set_jam_lineup` in `Station.jsx`.
- [x] iOS Safari audio cue unlock: synchronously create and resume shared `AudioContext` inside `Jt.jsx` and `Pbt.jsx` sound toggle `onChange` handlers (`web/src/state/audioCue.js`).
- [x] Join polling resilience: retain `waiting` (`claim_secret`) and keep polling with a reconnecting notice on transient network/`5xx` errors in `useRoleJoin.js`, clearing only on terminal `4xx` responses.

## Batch 4 — Edge Bugs & Co-HNSO Polish [done]

- [x] Mid-bout jersey-number edit keyed by `skater_id`: replace textarea roster editor in `HnsoConsole.jsx` with structured per-skater rows keyed by `sk.id` so editing jersey numbers or names preserves `sk.id`, `captain`, `alternate`, and recorded penalties/lineups/box trips.
- [x] Dark `--team` contrast & CSS `:has()` removal: switch `.pt-dot-pill` to a contrast-safe dark surface with colored `--team` ring and replace all 3 remaining `:has()` selectors in `web/src/styles/layout.css` with explicit classes (`has-master-desk`, `has-dual-panels`, `is-invalid`).
- [x] Co-HNSO StatsBook template fallback: fall back to `bout.OwnerID`'s uploaded template in `queueStatsbook` (`RequestStatsbook` and `FinalizeBout`) when a Co-HNSO has no personal template.
- [x] `ValidateTemplate` OOM / early-rejection guard: bound worksheet XML expansion with `UnzipXMLSizeLimit` and reject workbooks missing required WFTDA sheets immediately after `GetSheetList()`.
- [x] Drop external Google Fonts: remove `fonts.googleapis.com` / `fonts.gstatic.com` `<link>` tags from `web/index.html` and `web/app.html`, remove `FONT_ORIGINS`/`cacheFirstFont` from `web/public/sw.js`, and bump `CACHE` to `jamline-shell-v7`.

# Ops & Runtime Hardening

- [x] SSM stale-on-error fallback: return cached `RealtimeInfo` with a warning log on transient SSM refresh errors in `internal/wiring/wiring.go` while still failing on cold start.
- [x] `awsapi` signer race & S3 body drain: replace lazy unsynchronized signer init with a shared `defaultSigner` in `internal/awsapi/client.go` and drain S3 response bodies on success in `internal/awsapi/s3.go`.
- [x] `lambdart` response status check & IPv6 `RemoteAddr`: return an error with a bounded body snippet on non-2xx `/response` or `/error` posts in `internal/lambdart/runtime.go`, and format `RemoteAddr` via `net.JoinHostPort` in `internal/lambdart/httpapi.go`.
- [x] Chunked team/skater deletion in `DeleteAccount`: delete owned teams in batches of 5 per transaction in `internal/service/auth.go` before `deleteUserRecord` so accounts near the 50-team cap stay under DSQL's 3,000-row transaction limit.
- [x] Run `cmd/migrate` before `tofu apply`: migrate existing Aurora DSQL clusters before `tofu apply` in `mise-tasks/infra/deploy`, keeping post-apply migration as a first-time bootstrap fallback.



