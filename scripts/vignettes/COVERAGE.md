# JamLine Playwright Vignette & Help Center Coverage Matrix

Every route, officiating role, alternate view, display mode, and real bout-night edge case is exercised across three focused Playwright specs and merged into `web/public/docs/help/` via `mise run docs:walkthroughs` (and against live prod via `mise run web:smoke-live`).

| Spec File | Help Center Chapters | Verified Workflows |
|---|---|---|
| `bout-night.spec.mjs` | `getting-started`, `crew-onboarding`, `officiating-consoles`, `displays-and-broadcast`, `resilience-and-failover`, `final-and-statsbook` | Landing, `/manifest.webmanifest`, Sign-Up, Dashboard, HNSO Hub + Crew QR modal, NSO Join `<optgroup>`, all alternate roles (`sbo`, `sk`, `sk1`, `sk2`, `pt`, `pt1`, `plt1`, `pbt`, `jt`), all 7 display modes (Arena TV, white Projector, LED, OBS Lower-Third & Corner-Bug, Fan Phone + Penalties modal), offline outbox flush, SBO Master Clock transfer, Intermission sponsor takeover, Finalize, StatsBook `.xlsx` download |
| `scoring-and-timeouts.spec.mjs` | `scoring-and-timeouts` | Solo Both-Teams Scorekeeper (`sk`) scoring both Home & Away live, **Star Pass** & **Lost Lead**, **SBO Undo** after accidental jam end, **Team Timeout** (`TO 3 → 2`), **Official Review** retained (`OR 1`) |
| `hnso-takeover-and-penalties.spec.mjs` | `hnso-takeover-and-penalties` | HNSO Read-Only Peek → **Take control** lockout (volunteer SBO drops to Standby), multi-seat `pt1` + `pt2` recording **7-penalty Foul-Out** (skater disabled on `plt1`), `pbt` `+1 pen` / `Stand` / `Release`, HNSO **All Penalties Edit** (`#7 B → #12 X`) reflected live in Fan Penalties modal |
