# Design

Agreed with the user on 2026-12-06. See `docs/mcp-research.md` for data and auth facts.

## Purpose

A daily, educational recap of the US market after the close, for an owner who is new to trading. Strictly read-only: never trades, never changes account state (see CLAUDE.md).

## Run model

- One command, `go run ./cmd/bot` (user decision, 2026-12-15; it replaced the always-open Claude Code session and `/start-reporter`). The bot is a Go process that:
  - serves the dashboard;
  - at startup, checks the Robinhood login and catches up missed reports (PC off or asleep);
  - writes the report at 3:35pm CT on weekdays (market closes 3:00pm CT), then deletes old reports;
  - runs the paper trader (see `trading-spec.md`).
- Work that needs judgment runs Claude Code headless (`claude -p "/daily-report"`) with a per-job tool allowlist and `--permission-mode dontAsk`: any tool not on the list is denied without a prompt, and the project's deny rules and the rh-guard hook still apply. Everything mechanical runs in Go, and Claude isn't started when there's nothing to write or decide.
- `go run ./cmd/bot install` starts it at logon (one Task Scheduler entry).
- PC sleep settings are left alone; catch-up covers missed runs.
- Days with no trading session (weekends, holidays) produce no report.

## Pipeline for one report

1. **Fetch (Go, deterministic):** `cmd/reporter` logs in to the Robinhood MCP with its own OAuth client, calls only `guard.Allow` tools, and writes the day's raw data plus pre-computed tables to `reports/YYYY-MM-DD/`.
   - Fallback if Robinhood refuses the Go client: Claude fetches through MCP tools, and a PostToolUse hook saves raw responses verbatim so numbers never pass through the model.
2. **Write (Claude):** reads the data and tables, uses built-in web search for free news that backs up the data (sources linked; no unsourced causes; say so when the reason is unknown), and writes `reports/YYYY-MM-DD.md`.
3. **Notify:** Windows desktop notification with the report path.

## Report outline (about a 5-minute read, 800–1,200 words)

1. The day in one sentence
2. Big picture: S&P 500, Nasdaq-100, Dow, VIX, with daily change
3. Sectors: the 11 SPDR sector ETFs ranked
4. Your tickers: daily move, 52-week position, RSI, analyst target (prices only, no holdings)
5. Biggest movers: Robinhood "Daily movers" list, with sourced news
6. Concept of the day: one new idea useful to a new trader, prioritizing jargon, trade-specific ideas, and strategies. It need not relate to the day's data, and is never repeated (tracked in `reports/concepts.json`)
7. Tomorrow: earnings from large caps and from followed tickers
8. What I changed and why

Jargon gets a one-line explanation the first time it appears in a report.

## Data and privacy

- Followed tickers: `config/watchlist.local.json` (gitignored; symbols only, from the user's holdings).
- The user's portfolio (quantities, costs, balances) never appears in reports.
- `reports/` is gitignored. The repo lives in OneDrive, so reports and the ticker config sync there.
- Retention: only the current and previous week's reports are kept (weeks start Monday). The bot deletes older ones after each report run (`report.Cleanup`). `reports/concepts.json` is never deleted.
- The OAuth token can trade (the only scope is `internal`), so it lives in `%APPDATA%\robinhood-reporter\`, outside the repo and outside OneDrive.

## Self-improvement

- Repetitive steps become Go code (a `reporter` subcommand or a bot job), to save tokens. `scripts/` holds only `notify.ps1`.
- Lessons go into skills (`.claude/skills/`), scripts, CLAUDE.md, or Go code, and are listed in that day's report.
- Automated runs put every repo change on an `agent/<topic>` branch and open a pull request for the user to review and merge. They never commit to `main`.
- Guardrail files are never edited by agents.

## Build order

1. Test whether a Go OAuth client can log in to the Robinhood MCP (registration, PKCE browser login, refresh).
2. `cmd/reporter fetch`: data collection, trading-day detection, missed-day detection.
3. Skill `/daily-report`, plus the notification script. (`/start-reporter` was later replaced by `cmd/bot`.)
4. First real report on the next trading close.
