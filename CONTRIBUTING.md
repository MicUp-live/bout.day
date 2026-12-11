# Contributing to bout.day

Thanks for helping maintain bout.day. `AGENTS.md` has the full project rules; this guide summarizes what contributors need.

## Development setup

Docker must be running: `mise run db:up` starts PostgreSQL 16 in a container.

```bash
mise install
mise exec -- lefthook install   # pre-commit hook that runs mise run check
mise run db:up
mise run dev                    # API on 127.0.0.1:8080, Vite dev server on http://127.0.0.1:5173
```

Run the checks before every commit (the pre-commit hook runs the same set):

```bash
mise run check                  # Go lint, shellcheck, engine parity, contracts, OpenTofu validate, legacy-scan
mise run web:vignettes          # Playwright stories across Desktop/Tablet/Phone viewports
```

Database stories need the database; set `JAMLINE_SKIP_DB_TESTS=1` only to opt out explicitly.

## Tests

- Commit tests only in `tests/contracts/`, one user story per test, plus the Playwright stories in `scripts/vignettes/`.
- Local TDD tests (`*_local_test.go`, `*.local.test.js`) are throwaway; never commit them.
- Any schema, API or AppSync change needs matching contract test updates in the same commit.
- Never add tests under `internal/engine`.
- Engine, rules and StatsBook behavior follows [CRG ScoreBoard](https://github.com/rollerderby/scoreboard); note intentional differences in the tests or in a why-comment.

## Frontend

- Support iPadOS 15.4+ and Chromium 100+. Avoid `@scope` and use `:where(...)` nesting; use the helpers in `web/src/state/compat.js` for newer APIs such as `toSorted`.
- `mise run web:legacy-scan` must report 0 findings.
- NSO routes (`/nso/*`) and officiating and display views stay free of ads and of donation or cost copy.

## Code style

- Write comments only for a non-obvious why (concurrency, fencing, browser quirks).
- Add no new dependencies without discussing it first in an issue.
- Keep `internal/engine` free of external dependencies.

## Commits

Use Conventional Commits through convco, with subjects of 72 characters or fewer:

```bash
mise exec -- convco commit --feat -s landing -m "fit the homepage on one laptop screen"
```

## Issues and pull requests

- Report bugs and propose features in [GitHub Issues](https://github.com/MicUp-live/bout.day/issues). Include the browser and device, the route, and steps to reproduce.
- Open pull requests against `main` in [MicUp-live/bout.day](https://github.com/MicUp-live/bout.day). Describe the user story, list the checks you ran, and keep each PR focused.
- CI runs `mise run ci` (checks, vignettes and security scans) on every pull request.

## Supporting the project

bout.day is free, and hosting is covered out of pocket. To support the non-profit derby leagues of the developers who maintain it, see [Supporting Derby](README.md#supporting-derby) and [`.github/FUNDING.yml`](.github/FUNDING.yml). To list your league, add it to `web/src/state/maintainerLeagues.js`. Keep donation and cost copy off in-app officiating and display views.
