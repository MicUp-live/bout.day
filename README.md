# bout.day

bout.day (formerly bout.day) is a modern, serverless flat-track roller derby scoreboard and NSO officiating suite built with **Go 1.26**, **Preact + Signals**, **Amazon Aurora DSQL**, and **AWS AppSync Events**.

Inspired by the upstream [CRG ScoreBoard (`rollerderby/scoreboard`)](https://github.com/rollerderby/scoreboard), bout.day replaces the legacy local Java/Jetty server with a zero-install browser PWA designed to run live bouts from any phone, tablet, laptop, TV, gym projector, LED matrix, or OBS broadcast overlay.

> **Note:** This repository is open-sourced under the Apache-2.0 License primarily for reference and community transparency. The production Terraform/OpenTofu backend is configured for `bout.day`.

## Key Features

* **Zero-Account Volunteer Onboarding:** Only the Head NSO signs in to manage teams (with reusable **Edit roster**), sponsors, and bouts. Volunteer NSOs scan the HNSO Hub's inline QR code or join link, enter their name and 6-digit PIN, pick a station, and wait for 1-tap HNSO approval.
* **Flexible Crew Staffing:** Supports both full officiating crews and small-league solo operators across phone, tablet, and laptop layouts:
  * **Score & Clocks:** Scoreboard Operator (`sbo`, with Overtime, Additional Jam & timeout start guard), configurable Jam Timer (`jt`: default Read-only with 5-second lineup cues or opt-in Active eJT), Solo Both-Teams Scorekeeper (`sk`), Home/Away Scorekeepers (`sk1`, `sk2`).
  * **Penalties & Lineup:** Zero-scroll 3-tab Penalty Trackers (`pt`, `pt1`, `pt2`) supporting ref-call-order entry (**By Team**, **By Number**, or **By Penalty**) with a 20-second quick **Edit/Undo** bar, plus Solo Both-Teams (`plt`) and Home/Away (`plt1`, `plt2`) Lineup Trackers with a tap/hold-slide `[Jammer | Blocker | Pivot]` picker, **Injury (Sit 3)**, and forfeit warnings.
  * **Penalty Box & Head NSO:** Side-by-side Penalty Box Timer (`pbt`) with Stand/Done cues, 3rd-blocker Queue, Jammer Swap shortening, Pause/Resume, and between-jams Substitution; plus a zero-scroll Head NSO Hub (`hnso`) with **Show QR**, safe read-only station peek, explicit lockout control, **All Penalties** audit/editor, **Edit rosters**, and **Remove skater**.
* **Venue & Broadcast Display Modes (`/b/:code`):**
  * **Fans:** Zero-scroll phone/tablet scoreboard with an optional Penalties modal.
  * **Arena TV (`?mode=arena`):** Full-viewport broadcast jumbotron with live jam progress bar and automatic intermission/timeout sponsor takeovers.
  * **Gym Projector (`?mode=projector`):** High-contrast white canvas with bold black typography designed to stay legible under bright overhead gym lights.
  * **Low-Res LED (`?mode=led`):** Pure-black, oversized digits with zero clutter for hockey/rink LED walls.
  * **OBS Overlays (`?mode=overlay&sponsors=1&lower-third` or `&corner-bug`):** Transparent Browser Sources with a floating glass lower-third or stacked TV corner scorebug.
* **Ruleset-Driven, Not Hard-Locked:** Human officials enforce the rules; bout.day records what officials decided using configurable ruleset defaults and UI cues rather than rigid hard-coded rule walls, keeping the scoreboard adaptable to future rule updates, scrimmages, and alternate leagues.
* **Bout-Night Resilience & StatsBook Export:** Client-side IndexedDB FIFO outbox for brief Wi-Fi drops, single-device lease fencing for zero-downtime SBO Master Clock handoffs, and asynchronous StatsBook `.xlsx` export.

## Architecture

* **Frontend (`web/`):** Preact + Signals + Vite + Modern CSS (`@layer`, OKLCH, `color-mix()`, Container Queries), hosted on S3 behind CloudFront.
* **Backend (`cmd/`, `internal/`):** Pure-Go zero-dependency rules engine (`internal/engine`), ARM64 Go 1.26 AWS Lambdas (`api`, `appsync-auth`, `worker`, `migrate`), API Gateway HTTP API v2, Aurora DSQL (PostgreSQL 16 locally), AppSync Events WebSockets, and SQS.
* **Infrastructure (`infra/`):** OpenTofu IaC with S3 native lockfile state and `Project = "JamLine"` cost-allocation tags.
* **Help Center & Vignettes (`scripts/vignettes/`, `web/public/docs/help/`):** Multi-device Playwright vignettes serve double duty as end-to-end QA tests (with automated overflow, broken-image, and console/runtime error checks) and a published multi-page Help Center.

## Offline Local Binary (No Cloud Required)

For venues without internet access or self-hosted single-machine operation, JamLine also builds into a single self-contained `jamline` executable (`cmd/local`) with the web UI, pure-Go SQLite database, local disk object storage, in-process StatsBook export, and Server-Sent Events (SSE) live updates baked in — requiring **zero cloud resources** or external databases.

Download a prebuilt archive from [GitHub Releases](../../releases) (Linux `amd64`/`arm64`, macOS `amd64`/`arm64`, Windows `amd64`), or build locally:

```bash
mise run build:local
./bin/jamline
```

On startup, `jamline` prints both the `http://localhost:8080` URL and any detected venue LAN IPv4 addresses so NSO phones, tablets, arena TVs, and OBS overlays can connect over local Wi-Fi.

Common flags:
* `-listen :8080` (`JAMLINE_LISTEN`): HTTP bind address (`:8080` for venue LAN, `127.0.0.1:8080` for localhost only)
* `-data-dir <path>` (`JAMLINE_DATA_DIR`): directory for `jamline.db`, auto-generated `token.key`, and local sponsor/StatsBook files
* `-statsbook-template <path>` (`STATSBOOK_TEMPLATE`): optional path to the blank WFTDA StatsBook `.xlsx` workbook (also auto-detected if placed beside the `jamline` binary as `statsbook-blank.xlsx`)
* `-secure-cookies`: set when serving behind a local HTTPS reverse proxy

## Local Development

Install tools with [`mise`](https://mise.jdx.dev/):

```bash
mise install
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

The blank StatsBook `.xlsx` template is gitignored. To enable `.xlsx` export locally and in builds, place the blank workbook at:

```text
internal/statsbook/templates/statsbook-blank.xlsx
```

## Deployment

Copy `infra/terraform.tfvars.example` to `infra/terraform.tfvars` (gitignored), verify your AWS credentials, and run:

```bash
mise run infra:deploy
```

## Upstream Attribution & License

bout.day's flat-track ruleset behavior and StatsBook export structure owe a huge debt to the volunteers behind [CRG ScoreBoard (`rollerderby/scoreboard`)](https://github.com/rollerderby/scoreboard).

Licensed under the [Apache License, Version 2.0](LICENSE).
