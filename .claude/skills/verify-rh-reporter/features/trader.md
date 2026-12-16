# Paper trader

`trader` is the phase 1 paper-trading command. At each scheduled run it sells positions whose exit rule fired, lists the live buy signals as candidates, and fills Claude's proposal on paper at live quotes after checking every limit. After the close it settles the day for the report. It never calls an order tool.

## Sub-features

- `trader-preview` prints today's market filter, account and signals at any time, without acting or writing files.
- `trader-status` prints the phase, kill switch, loss stop, limits, cash, positions and scorecards, offline.
- `trader-window` refuses to act outside a run's 20-minute window or when the market is closed (exit 4).
- `trader-watch` checks stops; with no positions it prints `nothing to watch` without calling Robinhood.
- `trader-stop` creates `STOP`, after which acting commands exit 5.
- `trader-loop` is the full day (scan, proposal, run, next-day exit, T+1 settlement, settle), proven by the package tests with a fake Robinhood.

## How to get to it (user POV)

- `go run ./cmd/trader <scan|sync|run|settle|status|stop>` in the repo root; `/trade-run N` on the schedule. Pass `-dir <scratch>` to keep a verification run away from the user's real `trading/` ledger.

## Driving it with verify.ps1

Preconditions:

- A run is up (`v up`; call its run dir `<run>`). The preview needs a valid login (`v doctor` not exiting 3). Commands run with plain `go run` from the repo root, always with `-dir <run>/trading`.

- **Preview.** `go run ./cmd/trader scan -preview -dir <run>/trading`. Exit 0. Stdout has a `market open:` line with the market filter (SPY vs its 200-day average), an `equity $100.00` line, and then `signal`/`filtered` lines or `no candidates`. Nothing is written under `<run>/trading` except `cache/`.
- **Status.** `go run ./cmd/trader status -dir <run>/trading`. Exit 0. Stdout starts `phase 1 (paper)` and lists `dip`, `breakout` and `momentum`.
- **Window.** Outside 9:15-9:35am CT: `go run ./cmd/trader scan -run 1 -dir <run>/trading`. Exit 4 with `skipped:` and the reason on stderr.
- **Kill switch.** `go run ./cmd/trader stop -reason verify -dir <run>/trading`, then `go run ./cmd/trader scan -run 1 -dir <run>/trading`. Exit 5 with `halted:`. Remove `<run>/trading/STOP` afterwards; never run `resume`.
- **Watch.** `go run ./cmd/trader watch -dir <run>/trading`. Exit 0, stdout `nothing to watch` (the scratch ledger is empty).
- **Full loop.** `go test ./internal/trade/ -run 'TestPaperDay|TestWatchStop|TestRunChecks|TestNoOrderTools' -v`. All pass.
- **Proof.** The command transcripts, plus a `v note` for each sub-feature.

## Gotchas

- Without `-dir`, the commands use the real `trading/` ledger. Never verify against it.
- After the close, Robinhood may not have published that day's daily bar for hours; the preview says so in a `note:` line and uses the previous close.
- `scan -run N` inside a real run window would sell positions in the scratch ledger only, which is empty, so it's harmless, but don't write proposals there.
