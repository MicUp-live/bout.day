# JamLine Playwright Vignette & Help Center Coverage Matrix

Every route, officiating role, alternate view, display mode, and modal is exercised by `scripts/vignettes/bout-night.spec.mjs` and published to `web/public/docs/help/` via `mise run docs:walkthroughs`.

| Area | Route / Mode / Role | Chapter | Automated QA Checks |
|---|---|---|---|
| **Landing & Auth** | `/`, `/login`, `/dashboard` | `getting-started` | Overflow, broken images, `pageerror`, `console.error` |
| **Crew Onboarding** | `/b/:code/nso/hnso` (tablet + phone), `/b/:code/nso/join` | `crew-onboarding` | PIN join, role `<optgroup>`, approve/revoke |
| **Clocks & Timing** | `sbo`, `jt` | `officiating-consoles` | Start/End jam, timeouts, read-only Jam Timer |
| **Scorekeepers** | `sk1` (Home), `sk2` (Away), `sk` (Both Teams tablet + phone) | `officiating-consoles` | Lead, trips, 0–4 numpad, dual-team quick-score |
| **Penalty Trackers** | `pt` (By Team / By Number / By Penalty), `pt1` (Home), `pt2` (Away) | `officiating-consoles` | Zero-scroll 3-tab ref-call-order entry |
| **Penalty Box** | `pbt` (Home/Away side-by-side boxes) | `officiating-consoles` | Seat skater, live timer, Release |
| **Head NSO Hub** | Safe Read-Only Peek, Take Control switch, All Penalties audit/edit | `officiating-consoles` | Lockout toggle, penalty edit/delete |
| **Venue & Fan Displays** | Fan Phone (+ Penalties modal), Fan Tablet, Arena TV, Projector (light), LED, OBS Lower-Third, OBS Corner-Bug | `displays-and-broadcast` | All 7 display modes + ad-free NSO assertion |
| **Failover & Final** | Offline outbox flush, SBO Master Clock transfer, Intermission takeover, Finalize, StatsBook `.xlsx` | `resilience-and-failover`, `final-and-statsbook` | IndexedDB queue, lease fencing, PK zip header |
