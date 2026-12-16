---
name: trade-run
description: One paper-trading decision run (sync exits, scan signals, choose, place on paper). Started headless by the bot (`cmd/bot`) at 9:15am, 11:45am and 2:30pm CT with the run number, only when there is something to decide; only run 3 buys.
disable-model-invocation: true
---

# Trade run

The argument is the run number: 1, 2 or 3. Run commands from the repo root. A run is valid for only 20 minutes after its scheduled time, so work quickly.

**Runs 1 and 2 review positions only:** their candidates list is always empty (signals show as `filtered`), and the proposal is holds or early sells plus a `no_trade_reason` such as "buys happen at run 3". With no positions, write that proposal and run it without any news search. **Run 3 buys.** Stops are also checked every 15 minutes by `trader watch`, which runs without you.

Phase 1 is **paper trading**: `cmd/trader` fills orders on paper at live quotes and never sends a real order. Go code owns every limit and every exit; you only choose among live signals and explain the choice.

## Never

- Call a Robinhood order, review, cancel or approval tool, or pass one to `reporter call`. Only `cmd/trader` trades.
- Edit `trading/ledger.json`, `internal/trade/limits.go`, `config/trading.local.json` or the guard files.
- Run `go run ./cmd/trader resume`: only the user lifts the kill switch or the loss stop. (`trader stop -reason "..."` is allowed if something looks badly wrong; say why in the notification.)
- Buy anything that isn't a candidate, resize an order to squeeze past a limit, or rerun a rejected order.

## Steps

`go run` exits 1 for any failure and prints the command's real exit code as `exit status N` on the last line of stderr. Go by that line (and the message before it), not by the shell's exit code.

1. **Sync and scan.** The bot (`cmd/bot`) runs the scan just before starting you, so if `trading/candidates/DATE/run-N.json` was generated in the last 10 minutes, use it and skip to step 2. Otherwise run `go run ./cmd/trader scan -run N`. It sells positions whose exit rule fired, then prints the candidates file path (`trading/candidates/DATE/run-N.json`) and a summary.
   - Exit 4 (outside the window, market closed, missed run): stop quietly. Missed runs are never caught up.
   - Exit 3 (login expired): run `scripts/notify.ps1` with the title "Trade run skipped" and the message "Robinhood login needed: go run ./cmd/reporter login". Then stop.
   - Exit 5 (kill switch): notify with the title "Trading halted" and the printed reason, then stop.
   - Exit 1: notify with the title "Trade run failed" and the error, then stop.

2. **Read the candidates file.** It has the account (settled cash, buys left, room left), the positions with their exit rules, `candidates` (signals you may buy), `filtered` (signals blocked by a rule, which need no decision), and the scorecards.

3. **Check the news, briefly.** Rules can't see news, so for each candidate and each position, look for something that breaks the strategy's premise: a pending acquisition (the price is pinned), fraud or an accounting problem, a guidance cut or a halted product. Use WebSearch in `standard` mode, all queries in one turn, at most 5: the company name plus what you're checking, e.g. "Microsoft stock news this week". Ordinary volatility is not a reason; the strategy expects it.

4. **Decide.** Write the proposal to the `proposal_path` from the candidates file:

   ```json
   {
     "date": "DATE", "run": N,
     "orders": [
       {"symbol": "MSFT", "side": "buy", "dollars": 25, "strategy": "dip",
        "signal_id": "DATE-runN-dip-MSFT", "thesis": "Why this one, in plain words"}
     ],
     "skipped": [{"signal_id": "...", "reason": "..."}],
     "holds": [{"symbol": "JPM", "decision": "keep", "reason": "No exit fired; nothing in the news changes the setup"}],
     "no_trade_reason": "Only when orders is empty"
   }
   ```

   - Every candidate is either ordered or skipped with a reason. Every position is either kept (in `holds`) or sold (an order with `"side": "sell"` and a `reason`).
   - **Size:** $25 per buy, the amount the backtest tested, unless settled cash or room left is smaller, then use what's left (at least $1). Use whole cents.
   - **Choosing:** stay within buys left. Prefer a higher score within a strategy, and spread buys across strategies rather than piling into one. Skipping a valid signal needs a concrete reason (news, earnings soon, already exposed to the same industry); "not sure" isn't one. Skips are scored against what the rule would have done.
   - **Selling early** is for a concrete reason from step 3, not for a dip: the strategy's stop handles losses.

5. **Place it.** Run `go run ./cmd/trader run -run N`. It rechecks every order against the limits and fresh quotes, fills the ones that pass on paper, and prints each fill or rejection.
   - Exit 7 (the proposal's shape is wrong; nothing was placed): fix what the errors list (a missing skip or hold, a wrong signal_id) and run it again once.
   - Rejections are final for this run. Don't rewrite the order to get around them.

6. **Notify** only when something filled: `powershell -NoProfile -ExecutionPolicy Bypass -File scripts/notify.ps1 -Title "Paper trade" -Message "<bought/sold SYMBOL $X (strategy)>"`.

The 3:35pm `/daily-report` settles the day (`cmd/trader settle`) and explains each run's decisions, so don't write a separate summary.
