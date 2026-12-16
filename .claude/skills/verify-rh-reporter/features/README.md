# RobinHood-Reporter verification map

This directory is the maintained source for verifying what the user can see and do in RobinHood-Reporter. Read this index before driving the app, then use the matching feature file as the recipe. `v` below means the helper shown in the skill: `powershell -NoProfile -ExecutionPolicy Bypass -File .claude/skills/verify-rh-reporter/scripts/verify.ps1`.

## Baseline preconditions

- `v up` has started a run (default seed: the user's finished reports, copied), and `v doctor` printed `HEALTHY`.
- Live journeys need a valid Robinhood login. If `doctor` exits 3, report those journeys as blocked ("login needed") and ask the user to run `go run ./cmd/reporter login`. Never run it yourself.
- Never drive an instance this run did not start (the user's own dashboard is on port 8765).

## Driving conventions

- Write dashboard paths without a leading slash (`open reports`). Use single quotes inside JS and CSS arguments.
- Start each recipe from `v open .` (Today) unless it says otherwise. Navigate the way a user does: nav links, the header search box, buttons.
- After every action that loads or navigates, `wait` for an observable condition. Never sleep.
- Prefer ids, `aria-label`, `data-range`, `aria-pressed`, `aria-current` and `href` handles over classes or positions.
- Live market numbers change: assert shape and behavior, not exact values.

## Proof and skip reporting

- Capture the action and the resulting state: a `text` or `eval` read before and after, plus a `shot` of the end state.
- CLI and hook proof is the transcript file the helper writes (command, stdin, exit code, stdout, stderr). For file side effects, also read the written files.
- Record each proven claim with `v note '<feature-id>: <what was observed>'`.
- Report an unreachable path with the command tried and the unmet precondition. Do not report one entry point as verified through a different one.
- Evidence stays in `.verify/evidence/<run>/`; seeded screenshots show the user's real tickers, so never publish them.

## Feature entry contract

Each feature file starts with an H1 title and one paragraph describing the user-visible behavior, then exactly four H2 sections in this order: `Sub-features` (short IDs, one line each), `How to get to it (user POV)` (every entry point), `Driving it with verify.ps1` (starts with `Preconditions:`, then labeled bullets pairing a user action with an exact command and an observable result), and `Gotchas`.

## Features

- [Today page](./today.md): the latest report with its visuals, the live price strip and Refresh, help popovers.
- [Reports and Concepts](./reports-and-concepts.md): the list of saved reports, a past day with prev/next, the A-Z concept glossary.
- [Ticker detail](./ticker.md): candlestick chart with 1M/3M/1Y ranges, the candle primer, key numbers, momentum, analysts, earnings.
- [Search](./search.md): header and page search, exact-ticker redirect, no-match state.
- [Reporter CLI](./reporter-cli.md): `check`, `call`, `missing`, `fetch` and their exit codes.
- [Bot](./bot.md): the orchestrator (no dashboard): start, single instance, schedule, one-off jobs, when Claude runs.
- [Paper trader](./trader.md): preview, status, run windows, the kill switch, and the full paper day.
- [Read-only guard hook](./guard-hook.md): rh-guard's allow, ask and deny decisions, failing closed.
