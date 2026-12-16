# Bot (orchestrator)

`bot` is the one command that runs everything: it serves the dashboard, writes the daily report (3:35pm CT and catch-up at startup), and runs the paper trader's runs and 15-minute stop-loss watch. It starts Claude headless only when there is a report to write or a trade decision to make.

## Sub-features

- `bot-start` serves the dashboard on 127.0.0.1:8765, checks the Robinhood login, and prints the schedule.
- `bot-single` refuses to start a second copy (the port is the lock).
- `bot-schedule` prints the next trade runs and reports.
- `bot-once` runs one job now; outside its window a trade run logs `skipped:` and starts no Claude.
- `bot-decides` starts Claude only with candidates or positions, proven by `TestTradeRunCallsClaudeOnlyWithADecision`.

## How to get to it (user POV)

- `go run ./cmd/bot` in the repo root (or at logon after `go run ./cmd/bot install`); `go run ./cmd/bot schedule`; `go run ./cmd/bot once trade-1`.

## Driving it with verify.ps1

Preconditions:

- No bot or dashboard is running on port 8765 (`v http` on it fails). Live steps need a valid login (`v doctor` not exiting 3).

- **Start.** Build it (`go build -o <run>/bot.exe ./cmd/bot`), start it in the background from the repo root, wait for `Robinhood connection ok` in its output, then `v http http://127.0.0.1:8765/`: HTTP 200. Stop it by its process id afterwards.
- **Single instance.** While it runs, start a second copy: exit 1 with `127.0.0.1:8765 is in use`.
- **Schedule.** `go run ./cmd/bot schedule`: a stop-loss line, then up to 8 `trade-N` / `report` lines with Central times.
- **Once.** Outside 9:15-9:35am CT: `go run ./cmd/bot once trade-1`. The log line says `skipped: run 1 ... missed`, and no new file appears in `trading/log/claude/`.
- **Decides.** `go test ./internal/bot/ -v`. All pass.
- **Proof.** The transcripts, plus a `v note` for each sub-feature.

## Gotchas

- The bot uses the real `trading/` and `reports/` directories, and its startup report job deletes reports older than last Monday. Only prove `once trade-N` outside its window, where nothing changes.
- Never start it with `claude` missing from PATH: it refuses to start.
