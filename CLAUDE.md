# RobinHood-Reporter

Daily, educational market reports built from the Robinhood MCP server (`robinhood-trading`). Written in Go. The owner is new to trading: reports should explain concepts, not just list numbers.

## Hard rule: read-only, never trade

This project must never place, review, cancel, or approve an order, exercise an option, or change account state (watchlists, alerts, scans). No exceptions, including "just testing" or "simulate only".

- The policy lives in `internal/guard/guard.go`: deny by default, with explicit allow (public market data) and ask (private account data) tiers.
- Claude Code enforces it twice: `permissions.deny` in `.claude/settings.json`, and the `PreToolUse` hook `cmd/rh-guard`, which denies every Robinhood tool not on the allowlist, including tools the server adds later.
- Go code that talks to the MCP server must call `guard.Check(tool)` before every tool call. `Check` rejects the ask tier too, because unattended runs have no human to approve.
- Agents may not edit `.claude/settings.json` or `internal/guard/guard.go` (denied in settings). If a new read-only tool is needed, ask the user to add it, and update the settings allow list in the same change; `internal/guard/settings_test.go` fails if the two drift.
- If a tool call is blocked, stop and tell the user. Do not retry or look for a workaround.
- One Robinhood account is agent-enabled and the OAuth scope (`internal`) is not read-only, so these guards are the real safety boundary, not a formality.

## Working style

- Create scripts for repetitive tasks to save tokens. If a step is done more than once (fetching, formatting, checks, setup), turn it into a script or a Go command instead of re-deriving it each run.
- Self-improve: when a mistake happens or a process can be better, capture the fix as a script, a skill (`.claude/skills/`), or a note in this file, whichever fits. Guardrail files are never touched.
- Automated runs (anything working without the user, such as the agent running `/daily-report`) must put every repo change, including skills and docs, on an `agent/<topic>` branch and open a pull request. They never commit to `main` or merge a PR; the user reviews and merges. The reporter also lists its changes in that day's report under "What I changed and why".
- When the user is working with you directly, make changes on the current branch; no separate branch or PR unless they ask.
- Keep dependencies minimal; prefer the standard library.

## Commands

- Test: `go test ./...`
- Vet/format: `go vet ./...` and `gofmt -l .`
- Reporter: `go run ./cmd/reporter <login|check|call|schema|fetch|missing>` (see the doc comment in `cmd/reporter/main.go` for flags and exit codes). Use `call <tool> '<json>'` to inspect a read-only tool's raw response instead of writing a one-off script. Use `schema <tool>` to read any tool's parameters, denied ones included: it lists definitions and never calls the tool.
- Backtest: `go run ./cmd/backtest [-strategy NAME] [-markdown] [-offline] [-refresh]` runs the strategy gate from `docs/strategies.md` (exit 6 = a strategy failed the gate). Market data is cached in `trading/cache` for 12 hours.
- Paper trader: `go run ./cmd/trader <scan|sync|run|watch|settle|status|stop>` (see the doc comment in `cmd/trader/main.go`). `scan -preview` shows today's signals at any time without acting. Only run 3 buys; `watch` (stops only, no Claude) runs every 15 minutes from Task Scheduler via `scripts/trader-watch.ps1`. Never run `resume`: it is for the user.
- Dashboard: `go run ./cmd/dashboard`, then open http://127.0.0.1:8765. Loopback only; reads saved reports plus live market data through `rhmcp`. Spec: `docs/dashboard-spec.md`.
- The environment is Windows; `make` and `jq` are not installed.

## Running the reporter

- `/start-reporter` starts the always-on run (health check, weekday 3:35pm CT schedule, catch-up). The schedule fires `/daily-report`.
- Design and decisions: `docs/design.md`.

## Layout

- `internal/guard`: the read-only tool policy and its tests.
- `cmd/rh-guard`: Claude Code PreToolUse hook that enforces the policy.
- `internal/rhauth`: the reporter's own Robinhood OAuth login. Credentials live in `%APPDATA%\robinhood-reporter`.
- `internal/rhmcp`: the guarded MCP client; the only path from Go to Robinhood.
- `internal/dashboard`: local web dashboard (handlers, in-memory cache, embedded templates and static files; Lightweight Charts vendored under `static/vendor`).
- `internal/strategy`: the trading playbook (signals, exits, market filter), shared by the backtester and the future live scanner. `internal/backtest`: the gate (signal test and $50 sleeve test). `internal/market`: split-adjusted daily bars and earnings through `rhmcp`, cached. Spec: `docs/trading-spec.md`, `docs/strategies.md`.
- `internal/trade` and `cmd/trader`: the phase 1 paper trader (limits in `limits.go`, which agents never edit; ledger of fills; proposal validator). Paper only: no order tools.
- `internal/report`: fetches data, computes moves, renders the report skeleton. `testdata/` holds recorded responses for a neutral watchlist; keep the user's tickers out of fixtures.
- `scripts/`: `notify.ps1` (desktop notification), `check-report.ps1` (report done?), `cleanup-reports.ps1` (retention), `trader-watch.ps1` and `install-trader-watch.ps1` (the 15-minute stop-loss check; the user installs it).
- `.claude/skills/`: `daily-report`, `start-reporter`, `trade-run` (one paper-trading decision run), `cleanup-reports`, `verify-rh-reporter` (drives the dashboard in headless Edge, the reporter CLI and the guard hook to prove a change works; evidence goes to `.verify/`, gitignored).
- `reports/` (gitignored): `DATE.md`, `DATE/data.json`, `DATE/raw/`, `concepts.json`. Only the current and previous week's reports are kept (weeks start Monday); `concepts.json` is kept forever. `config/watchlist.local.json` (gitignored): followed tickers. `config/universe.json`: the S&P 100 trading universe (public, committed). `trading/` (gitignored): market-data cache, backtest results, and later proposals and the ledger.
- `docs/mcp-research.md`: what the Robinhood MCP offers, data quirks, and auth findings. Read it before changing data fetching.
