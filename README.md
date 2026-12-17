# bout.day

[![SonarCloud Quality Gate](https://sonarcloud.io/api/project_badges/measure?project=MicUp-live_jamline&metric=alert_status)](https://sonarcloud.io/project/overview?id=MicUp-live_jamline)
[![SonarCloud Reliability Rating](https://sonarcloud.io/api/project_badges/measure?project=MicUp-live_jamline&metric=reliability_rating)](https://sonarcloud.io/project/overview?id=MicUp-live_jamline)
[![SonarCloud Security Rating](https://sonarcloud.io/api/project_badges/measure?project=MicUp-live_jamline&metric=security_rating)](https://sonarcloud.io/project/overview?id=MicUp-live_jamline)
[![SonarCloud Maintainability Rating](https://sonarcloud.io/api/project_badges/measure?project=MicUp-live_jamline&metric=sqale_rating)](https://sonarcloud.io/project/overview?id=MicUp-live_jamline)

bout.day (formerly JamLine) is a modern, serverless flat-track roller derby scoreboard and NSO officiating suite built with **Go 1.26**, **Preact + Signals**, **Amazon Aurora DSQL**, and **AWS AppSync Events**.

Inspired by the upstream [CRG ScoreBoard (`rollerderby/scoreboard`)](https://github.com/rollerderby/scoreboard), bout.day replaces the legacy local Java/Jetty server with a zero-install browser PWA designed to run live bouts from any phone, tablet, laptop, TV, gym projector, LED matrix, or OBS broadcast overlay.

> **We don't want your Personal Information:** bout.day never collects, verifies, or sends email. Head NSO accounts use a plain **username** (for example, `DerbyName@League`)—existing accounts created with an email address keep that email as their username and can rename it anytime in **Account & Security** (`/profile`). Volunteer NSOs and coaches never create accounts at all.

> **Note:** bout.day is open source under the Apache-2.0 License (see [License](#upstream-attribution--license)). Contributions are welcome; see [CONTRIBUTING.md](CONTRIBUTING.md).

## Key Features

* **No Personal Information Required & Full Data Control:** Only the Head NSO signs in (username such as `DerbyName@League` + password, passkey, or one-time recovery codes via `/profile`—no email required) to create, edit, and delete teams (name, color, roster), sponsors (name, tier, link, rotation duration, image, pause/resume), and bouts (metadata, sponsors, owner-only deletion, and right-to-forget account erasure), and can add **Co-HNSOs** by username via **Share HNSO**. Volunteer NSOs and Bench Coaches scan the HNSO Hub's inline QR code or join link, enter their name and 6-digit PIN, pick a station, and wait for 1-tap HNSO approval—sessions persist across accidental tab closes in `localStorage`.
* **Flexible Crew Staffing:** Supports both full officiating crews and small-league solo operators across phone, tablet, and laptop layouts:
  * **Score & Clocks:** Scoreboard Operator (`sbo`, with Overtime, Additional Jam & timeout start guard), configurable Jam Timer (`jt`: default Read-only with 5-second lineup cues or opt-in Active eJT), Solo Both-Teams Scorekeeper (`sk`), Home/Away Scorekeepers (`sk1`, `sk2`) with a live left-to-right scoring trips table.
  * **Penalties & Lineup:** Zero-scroll 3-tab Penalty Trackers (`pt`, `pt1`, `pt2`) supporting ref-call-order entry (**By Team**, **By Number**, or **By Penalty**) with `?` Unknown quick-resolve and a 20-second quick **Edit/Undo** bar, plus Solo Both-Teams (`plt`) and Home/Away (`plt1`, `plt2`) Lineup Trackers with an auto-advancing `Jammer → Pivot → Blocker` selector, **Injury (Sit 3)**, and forfeit warnings.
  * **Penalty Box:** Use Stand/Done cues, the blocker queue and jammer exchange as assists. Override with **Resume**, **Force seat**, **Switch to jammer/blocker**, **Sub** or **Expired trips** → **Reopen +1 pen**. Leave the jam clock to SBO/JT, including after a solo jammer sits or PLT reports an injury.
  * **Lineups & scores:** Use **Save lineup anyway** for an unusual lineup. Enter points above the quick buttons live or in **Correct trip**. Confirm warnings with officials.
  * **Bench Coach:** Track box countdowns, sort by rest or penalties and plan the next lineup in the ad-free `coach1` and `coach2` views.
  * **Head NSO Hub:** Use **Show QR**, **Share HNSO**, station peek, lockout controls and **Master Control**. Edit rosters, remove or restore skaters and review **All Penalties** history. Confirm **Finalize early** only for a forfeit or official early end.
  * **Audit:** Filter **Activity / Audit Log** by domain, actor, period, jam or exceptions. Use **Export Audit Trail** for JSON or CSV before or after finalization. Restrict downloads to HNSO/Co-HNSO reviewers; files include crew identities, score changes and private notes.
* **Venue & Broadcast Display Modes (`/b/:code`):**
  * **Fans:** Zero-scroll phone/tablet scoreboard with an optional Penalties modal.
  * **Arena TV (`?mode=arena`):** Full-viewport broadcast jumbotron with live jam progress bar and automatic intermission/timeout sponsor takeovers.
  * **Gym Projector (`?mode=projector`):** High-contrast white canvas with bold black typography designed to stay legible under bright overhead gym lights.
  * **Low-Res LED (`?mode=led`):** Pure-black, oversized digits with zero clutter for hockey/rink LED walls.
  * **OBS Overlays (`?mode=overlay&sponsors=1&lower-third` or `&corner-bug`):** Transparent Browser Sources with a floating glass lower-third or stacked TV corner scorebug.
* **Ruleset-Driven, Not Hard-Locked:** Human officials enforce the rules; bout.day records what officials decided using configurable ruleset defaults and UI cues rather than rigid hard-coded rule walls, keeping the scoreboard adaptable to future rule updates, scrimmages, and alternate leagues.
* **Bout-Night Resilience & StatsBook Export:** Client-side IndexedDB FIFO outbox for brief Wi-Fi drops, single-device lease fencing for zero-downtime SBO Master Clock handoffs, and asynchronous StatsBook `.xlsx` export.

## Recovering queued clock taps

* Check the listed taps against the track and the Head NSO's record before choosing **Replay original times**. Replay up to 16 clock taps within five minutes.
* Wait for **Replaying…** to finish, even if the connection drops again. Do not re-enter the taps on another device.
* Keep independent scoring and penalty entries. If another clock, box, lineup or other timing-sensitive change prevents replay, reconcile with the Head NSO before choosing **Discard queued taps** and **Confirm discard**.

## Architecture

* **Frontend (`web/`):** Preact + Signals + Vite + Modern CSS (`@layer`, OKLCH, `color-mix()`, Container Queries), hosted on S3 behind CloudFront.
* **Backend (`cmd/`, `internal/`):** Pure-Go zero-dependency rules engine (`internal/engine`), ARM64 Go 1.26 AWS Lambdas (`api`, `appsync-auth`, `worker`, `migrate`), API Gateway HTTP API v2, Aurora DSQL (PostgreSQL 16 locally), AppSync Events WebSockets, and SQS.
* **Infrastructure (`infra/`):** OpenTofu IaC with S3 native lockfile state and `Project = "JamLine"` cost-allocation tags.
* **Help Center & Vignettes (`scripts/vignettes/`, `web/public/docs/help/`):** Multi-device Playwright vignettes serve double duty as end-to-end QA tests (with automated overflow, broken-image, and console/runtime error checks) and a published multi-page Help Center.

## Offline Local Binary (No Cloud Required)

For offline or single-machine operation, bout.day builds into a single `jamline` executable (`cmd/local`) with the web UI, Help Center, SQLite database, local object storage, in-process StatsBook export, and Server-Sent Events (SSE) live updates. Configure a blank workbook before using StatsBook export.

Download a prebuilt archive from [GitHub Releases](../../releases) (Linux `amd64`/`arm64`, macOS `amd64`/`arm64`, Windows `amd64`), or build locally:

```bash
mise run build:local
./bin/jamline
```

On startup, `jamline` prints both the `http://localhost:8080` URL and any detected venue LAN IPv4 addresses so NSO phones, tablets, arena TVs, and OBS overlays can connect over local Wi-Fi.

Common flags:
* `-listen :8080` (`JAMLINE_LISTEN`): HTTP bind address (`:8080` for venue LAN, `127.0.0.1:8080` for localhost only)
* `-data-dir <path>` (`JAMLINE_DATA_DIR`): directory for `jamline.db`, auto-generated `token.key`, and local sponsor/StatsBook files
* `-statsbook-template <path>` (`STATSBOOK_TEMPLATE`): path to a blank StatsBook `.xlsx` workbook. It also checks for `statsbook-blank.xlsx` beside the executable.
* `-secure-cookies`: set when serving behind a local HTTPS reverse proxy

## Local Development

Install tools with [`mise`](https://mise.jdx.dev/):

```bash
mise install
mise exec -- lefthook install
```

`db:up` runs PostgreSQL 16 in Docker, so Docker must be running. Start the local stack (database, migrations, the Go API on `127.0.0.1:8080` and the Vite dev server on `http://127.0.0.1:5173`) and stop it with Ctrl-C:

```bash
mise run dev
```

Run the fast local check suite (Go lint, shellcheck, OpenTofu validation, Chrome Modern Web Guidance legacy-scan, engine parity tests, and contract tests):

```bash
mise run check
```

Generate the multi-chapter Help Center and UI screenshots (`web/public/docs/help/`, gitignored) for local review or publishing:

```bash
mise run docs:walkthroughs
mise run docs:publish
```

### StatsBook Export Template

* Download a fresh blank US Letter or A4 workbook from [WFTDA StatsBook resources](https://resources.wftda.org/competition/statsbook/).
* Upload the workbook once in **Account & Security**. bout.day checks the layout and rejects workbooks with existing entries. Each Head NSO or Co-HNSO uses their own template when requesting an export.
* For offline installations, optionally set `STATSBOOK_TEMPLATE` or place `statsbook-blank.xlsx` beside `jamline` before startup to provide a fallback for accounts without an uploaded workbook.

## Deployment

Merging a pull request to `main` deploys production through the **Deploy production** workflow: it re-verifies `main`, plans, and stops before applying if the plan would delete or replace stateful resources (`mise run deploy:guard`), then tags the release. To deploy locally, copy `infra/terraform.tfvars.example` to `infra/terraform.tfvars` (gitignored), set `alert_email` and `origin_verify_secret`, verify your AWS credentials, and run:

```bash
mise run infra:deploy
```

## Supporting Derby

bout.day is free and open source, has no ads on officiating screens, and its hosting is covered out of pocket. The homepage shows last month's AWS hosting cost, published monthly by `.github/workflows/update-cost.yml` to `cost.json` in the site bucket.

* Support the non-profit derby leagues of the developers who maintain bout.day: [Brookings Area Roller Derby (BARD)](https://www.venmo.com/u/BrookingsAreaRollerDerby), a 501(c)(3), via Venmo Charity or its [Bonfire merch store](https://www.bonfire.com/store/brookings-area-roller-derby-merch/).
* Help maintain bout.day? Open a PR adding your non-profit league to `web/src/state/maintainerLeagues.js`. See [CONTRIBUTING.md](CONTRIBUTING.md).

## Upstream Attribution & License

bout.day's flat-track ruleset behavior and StatsBook export structure owe a huge debt to the volunteers behind [CRG ScoreBoard (`rollerderby/scoreboard`)](https://github.com/rollerderby/scoreboard).

Licensed under the [Apache License, Version 2.0](LICENSE).
See [NOTICE](NOTICE) for CRG ScoreBoard attribution.
