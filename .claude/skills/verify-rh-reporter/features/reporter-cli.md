# Reporter CLI

`reporter` is the command the daily run and the user use to check the Robinhood connection, inspect a read-only tool's raw response, list sessions that still need a report, and fetch a session's data into a report skeleton. Its exit codes tell the caller what to do next.

## Sub-features

- `cli-check` connects without a browser, counts server tools (flagging new, unreviewed ones) and prints an index quote.
- `cli-call` makes one guarded read-only call and prints the raw JSON.
- `cli-missing` prints sessions still needing a report, oldest first.
- `cli-fetch` writes `<out>/<date>.md` (skeleton with `<!-- WRITE:` placeholders), `<out>/<date>/data.json`, `<out>/<date>/raw/*.json` and `<out>/history/<date>.json`, and prints the report path.
- `cli-exit-codes` exits 3 login needed, 4 no session on that date, 5 finished report exists (without `-force`), 2 usage.

## How to get to it (user POV)

- `go run ./cmd/reporter <check|call|missing|fetch>` in the repo root. The helper runs the same code as a built binary, so exit codes are not rewritten by `go run`.

## Driving it with verify.ps1

Preconditions:

- A run is up (`v up`) so `.verify/runs/<run>/bin/reporter.exe` exists. Live subcommands need a valid login (`v doctor` not exiting 3).

- **Check.** `v reporter check`. Exit 0. Stdout has `connected: <n> tools on server (<m> new/unreviewed)` and a `get_index_quotes:` line with SPX and VIX.
- **Call.** `v reporter call get_index_quotes '{"symbols":["SPX"]}'`. Exit 0. Stdout is JSON with `data.quotes[0].symbol` `SPX` and a numeric `value`.
- **Missing.** `v reporter missing`. Exit 0. Stdout is zero or more `YYYY-MM-DD` lines, oldest first, none of which has a finished `reports/<date>.md`.
- **Fetch.** Use the run dir printed by `v up` (call it `<run>`): `v reporter fetch -out <run>/fetch -watchlist <run>/watchlist.json`. Exit 0. Stdout is `<run>/fetch/<date>.md`. Then confirm the side effects by listing `<run>/fetch` (the `.md`, `<date>/data.json`, `<date>/raw/`, `history/<date>.json`) and checking that the `.md` contains `<!-- WRITE:` placeholders.
- **No session.** `v reporter fetch -out <run>/fetch -date <a Saturday>`. Exit 4, stderr `no trading session on that date`.
- **Finished report exists.** Replace the placeholders in `<run>/fetch/<date>.md` (scratch copy only), then rerun the fetch for that date. Exit 5. With `-force` it is overwritten (exit 0).
- **Usage.** `v reporter bogus`. Exit 2 with the usage line.
- **Proof.** The `NN-reporter-*.txt` transcripts, plus a `v note` recording the files listed after `fetch`.

## Gotchas

- Never pass a trading or account-changing tool to `reporter call`, not even to watch the guard refuse it. The auto-mode check blocks such calls, and CLAUDE.md forbids them. `go test ./internal/guard ./internal/rhmcp` covers the refusal; the [guard hook](./guard-hook.md) recipe proves deny decisions without calling anything.
- `reporter login` is never run by an agent; the helper refuses it.
- The helper refuses `fetch` unless `-out` is inside the run dir, so it can never write into `reports/`. Pass `-watchlist <run>/watchlist.json` too, or fetch reads the user's private watchlist.
- `missing` always reads the real `reports/` folder (it has no `-out` flag). It is read-only, so that is safe, but its answer depends on the user's reports, not the run's.
- `fetch` makes dozens of live calls and takes tens of seconds. Prove it once per run, not in loops.
