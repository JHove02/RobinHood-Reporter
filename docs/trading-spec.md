# Automated trading spec (draft)

Draft started with the user on 2026-12-14. Phase 1 (paper trading) is built (2026-12-15; see "Phase 1 as built"); nothing is unblocked. The read-only rule in `CLAUDE.md` and `internal/guard` stays in force until the user personally changes the guard files for Phase 2 (see "Guardrail changes").

## Decisions

- **Goal: learn by doing, small stakes.** Every trade must be explainable, and the daily report teaches from it. Profit is secondary.
- **Decider: Claude, within hard limits and a strategy playbook.** Every trade comes from a named strategy in [strategies.md](strategies.md) (user, 2026-12-15). Code finds the live signals; Claude picks among them or passes. Strategy exits are binding, and Claude may only sell earlier, with a reason. Go code enforces the limits and the playbook, and Claude cannot change them.
- **Budget:** $100 at risk in the first live phase, at most $25 per order. The loss stop is 20% ($20).
- **Universe:** any of the S&P 100 (the 100 largest US companies in the S&P 500). The user has no preferred names.
- **Account:** a dedicated Robinhood MCP account that holds only the bot's money. It is a **cash account** (user, 2026-12-14): no margin, and the ledger buys only with settled cash.
- **Decision times:** three runs per trading day: 9:15am, 11:45am and 2:30pm CT. These are inside the regular session (8:30am–3:00pm CT) and clear of its first and last 15 minutes. The user changed this from one run on 2026-12-14. On 2026-12-15 the user moved all buying to run 3, now at 2:30pm (it was 2:15pm), the run closest to the close the backtest acted on. Runs 1 and 2 review positions only.
- **Stop-loss watch:** `trader watch` checks stops every 15 minutes during the session, in Go with no Claude (user, 2026-12-15). Exit signals and time limits are judged on the close, so they fire only at run 3.
- **Rollout:** paper, then approve each order, then autonomous (three phases, each with exit criteria).

## What Robinhood's docs say (checked 2026-12-14)

From Robinhood's support articles on external agents:

- **Dedicated account.** An external (MCP) agent trades only in a dedicated "Robinhood MCP account". It is a self-directed individual investing account that counts toward the limit of 10 such accounts. The agent can only trade with money deposited into it. It has read access to all the user's accounts but can place trades only in that one.
- **Trade approvals.** These are off by default for MCP accounts; the user turned them on for this account on 2026-12-06 (see `mcp-research.md`). With approvals on, the agent's orders become proposals that the user must review and place manually in the app. The agent cannot approve them, and only the user can toggle the setting (Agent settings, Safety Controls).
- **Order types agents can place for stocks:** market (by shares), market (by dollars), limit, stop limit, stop market. Dollar-based (fractional) orders are market orders only.
- **Account type.** Agentic accounts are cash or "limited margin", and margin borrowing isn't available in them. Agents place long orders only: no short selling.
- **Not covered by the docs:** fractional minimums (third-party guides say $1, regular hours only), extended hours for agents, and pattern-day-trader treatment. The no-same-day-round-trip limit below sidesteps the PDT question.

Sources: Robinhood support articles "Onboarding an external agent", "Trading with your agent", "Setting up an agent", "Robinhood Agents overview", and "Order types" (robinhood.com/us/en/support/articles/...).

## How a trading day works

Three decision runs (1 = 9:15am and 2 = 11:45am review positions; 3 = 2:30pm CT also buys), a stop-loss watch every 15 minutes, then one settle and the report:

0. **Watch (every 15 minutes, 8:45am–2:30pm CT, no Claude).** The bot (`cmd/bot`) runs the same check as `go run ./cmd/trader watch` in-process. It sells any position bought before today whose last trade is at or below its stop. With no positions it makes no Robinhood call.
1. **Sync (start of each run).** `go run ./cmd/trader sync` records fills and approvals from earlier runs and, in Phase 2, withdraws any proposal still waiting for approval. It then sells positions whose stop has fired and, at run 3 only, those whose time limit or exit signal has fired.
2. **Scan.** `go run ./cmd/trader scan -run N` evaluates every enabled strategy and writes `trading/candidates/DATE/run-N.json`: the live buy signals, ranked, with their stops, targets and time limits. Only run 3's candidates can be bought; at runs 1 and 2 the signals are listed as `filtered` for information.
3. **Decide.** Claude reads the candidates, news, the bot's ledger, and that day's earlier proposals and results. It writes `trading/proposals/DATE/run-N.json`: buys chosen from the candidates, plus keep-or-sell-early for every open position. "No trade this run" is valid.
4. **Validate and act.** `go run ./cmd/trader run -date DATE -run N` checks every order against the limits, and checks that the order's strategy signal is still live. It places the ones that pass (paper or real, depending on the phase) and rejects the rest with a reason. It never resizes or "fixes" an order.
5. **Settle (after the close, once).** The trader reconciles the whole day: fills, approvals, and expired proposals. It updates the ledger and writes `trading/log/DATE.jsonl`.
6. **Explain (3:35pm CT report).** The daily report gains a "Trades" section: each run's decisions or skips and why, the strategy and concept behind each, the strategy scorecards, and the bot's P&L next to what the same dollars would have done in SPY.

**Half days.** When the market closes early (noon CT, e.g. the day after Thanksgiving or Christmas Eve), only run 1 happens, and its proposals are withdrawn at 11:45am CT. The trader reads each session's real hours and never assumes a 3:00pm close.

**Missed runs are skipped, never caught up.** A decision is only valid for the market it was made in. A run that starts more than 20 minutes after its scheduled time (computer asleep, login needed) is logged as missed and does nothing; the next run goes ahead normally. This is the opposite of the reports, which do catch up.

Claude never calls a Robinhood order tool directly. Only `cmd/trader` can place orders, and only through `internal/trade`, which enforces the limits.

### Proposal format

```json
{
  "date": "2026-12-15",
  "run": 2,
  "orders": [
    {
      "symbol": "MSFT",
      "side": "buy",
      "dollars": 20.00,
      "strategy": "dip",
      "signal_id": "2026-12-15-run2-dip-MSFT",
      "thesis": "Why this candidate over the others, in plain words"
    }
  ],
  "skipped": [
    { "signal_id": "2026-12-15-run2-breakout-JPM", "reason": "Reports earnings Thursday" }
  ],
  "holds": [
    { "symbol": "JPM", "decision": "keep", "reason": "No exit fired; thesis unchanged" }
  ],
  "no_trade_reason": "Only when orders is empty"
}
```

The trader rejects a proposal that:

- leaves any open position without a `holds` entry or a sell order;
- leaves any candidate neither ordered nor `skipped` with a reason.

That forces Claude to account for every position and every signal at every run. Skipped signals are scored too, so the record shows whether skipping helped.

## Hard limits (enforced in Go, Phase 1 onward)

The ceilings live in `internal/trade/limits.go`, which agents may not edit (added to `permissions.deny` alongside `guard.go`). `config/trading.local.json` (gitignored, also edit-denied) can set lower values, never higher ones.

| Limit | Default |
| --- | --- |
| Total deployed (cost basis of bot positions plus open buys) | $100 |
| Per order | $25. Minimum $1. |
| Buys per day | 3 across all runs (not per run). Sells of existing bot positions don't count. |
| Buys per symbol per day | 1. A later run can't add to a symbol bought earlier that day. |
| Open orders per symbol | 1 |
| Universe | S&P 100 constituents in `config/universe.json`. The symbol must also be fractionally tradable (`get_equity_tradability`). |
| Instruments | Long stocks only. No options, crypto, margin, or short selling. |
| Order type | Dollar-based market orders: fractional shares are needed, since many S&P 100 stocks cost more than $25 a share. Sells are share-based market orders for the bot's exact fractional quantity. |
| Market-order protection | Regular session only, not in the first or last 15 minutes. Refuse if the quote is older than 60 seconds or the bid-ask spread is over 0.5%. |
| Same-day round trips | Never buy and sell the same symbol on the same day (no day trades). A buy from run 1 can't be sold in run 2 or 3. Positions from earlier days can be sold in any run. |
| Sells | Only shares the ledger shows the bot bought. The dedicated account makes this a backstop. |
| Loss stop | If bot equity falls $20 below the money put in, new buys stop and the user is notified. Sells are still allowed. Only the user can reset it. |
| Kill switch | If `trading/STOP` exists or `enabled` is false, no orders are placed and the bot's open orders are cancelled. |

**Universe file.** `config/universe.json` is public data and is committed. It records the S&P 100 list and its as-of date. When membership changes (quarterly), an automated run may open a PR to update it, which the user merges. A position in a symbol that leaves the index can still be sold.

## Phase 1 as built (2026-12-15)

`internal/trade` and `cmd/trader` implement the paper loop; `.claude/skills/trade-run` is Claude's decision step. Choices made while building it:

- **Live signals use the current price as today's close.** Each run builds the strategies' daily view from completed bars plus a provisional bar for today at the last trade price, so run 3 (2:15pm) is closest to the backtest, which acted at the close. Stops are checked against that price at each run, and the time limit counts today.
- **Fresh data or no run.** If Robinhood hasn't published the last completed session's daily bar, the acting commands refuse (the preview still runs, with a note). The market counts as open only if SPY traded in the last 10 minutes.
- **Fill model.** Buys fill at the ask, in shares rounded down to 6 decimals, costing exactly the dollars ordered. Sells sell the whole lot at the bid, proceeds rounded down to the cent. Proceeds settle the next weekday (T+1), and buys use settled cash only (holidays aren't counted, so settlement can be a day early around them).
- **One lot per stock.** A held stock can't be bought again, which is stricter than the spec's limits.
- **Signals Claude can't act on are listed as `filtered`, with the reason** (strategy full, earnings within 3 sessions, held, wide spread, daily limit), and need no skip entry. Candidates do.
- **Earnings blackout** uses one `get_earnings_calendar` call for the universe, 14 days ahead.
- **The ledger is the list of fills.** Cash, positions, closed trades and scorecards are recomputed from the fills every time, so the ledger always matches its fills; a fill that doesn't add up (a sell with no lot, negative cash) fails the check and nothing is saved.
- **Fractional check.** With `account_number` in `config/trading.local.json` (added by the user 2026-12-15), each run calls `get_equity_tradability`. A stock is buyable only if `fractional_tradability` is `tradable`, it is `tradeable` and `active`, and no account-type entry is untradable.
- **Each trade records SPY's price at entry and exit**, so the scorecards compare every strategy with SPY over the same holding periods.

- **Protected files** (user, 2026-12-15): `permissions.deny` covers `internal/trade/limits.go`, `config/trading.local.json`, `trading/ledger.json` and `go run ./cmd/trader resume`.

Not built yet:

- **Scoring skipped signals** against what the rule would have done. Skips are recorded in the results files.

## Phases

### Phase 1: paper trading (no Robinhood order tools)

- **Before paper starts:** each strategy must pass the backtest gate in [strategies.md](strategies.md). Only passing strategies are enabled.
- The trader runs the full daily loop but never sends an order. It needs only market-data tools that are already allowed (quotes, tradability, bars, technicals, earnings), so the guard stays unchanged.
- **Fill model.** A dollar buy fills at the ask at decision time; a sell fills at the bid. That is slightly pessimistic, which suits a test. The ledger keeps fractional shares to 6 decimals.
- **Ledger.** The ledger (`trading/ledger.json`) tracks paper cash ($100), lots, fills and P&L.
- **Exit criteria:** at least 15 trading sessions, zero limit violations (the validator's rejections are logged, not violations), the ledger matches recomputed fills, and the user reviews the record and says go.

### Phase 2: real orders, each approved in the Robinhood app

- Needs the guardrail changes below (made by the user), and $100 deposited in the MCP account.
- Before every order, the trader reads `get_trade_approval_setting` and refuses to place anything if approvals are off.
- With approvals on, each order becomes a proposal the user places manually in the app, and the trader sends a desktop notification for each batch. A proposal not placed before the next run is withdrawn (`decline_trade_approval`) by that run's sync before Claude decides again from fresh prices. Run 3's proposals are withdrawn at 2:45pm CT. Withdrawn proposals are logged as expired, not as errors, so a stale order can never be placed late. Three runs mean up to three approval rounds a day in this phase.
- **Reconciliation.** After the close, the ledger is checked against the MCP account's orders and positions. Any mismatch stops trading until the user looks.
- **Exit criteria:** at least 10 real orders approved and reconciled, no mismatches, and the user says go.

### Phase 3: autonomous within limits

- The user turns trade approvals off in the app and sets `phase: 3` in the config. The trader then accepts approvals being off. Every limit still applies.
- Raising the $100 or $25 ceilings is a separate decision by the user, made by editing the protected files.

## Guardrail changes (user only, at Phase 2)

Agents cannot make these changes: the files are edit-denied on purpose. The user makes them in one change, so `internal/guard/settings_test.go` stays green.

- **A new `Trade` tier in `guard.go`** listing exactly: `review_equity_order`, `place_equity_order`, `decline_trade_approval`, `cancel_equity_order`, `get_equity_orders`, `get_equity_positions`, `get_trade_approval_setting`, `get_trade_approvals`. Options, crypto and advanced orders stay denied.
- **`guard.Check` is unchanged** and still rejects the Trade tier. A new `guard.CheckTrade(tool)` passes it, and only `internal/trade` calls it. A test enforces that no other package does.
- **The `rh-guard` hook and `permissions.deny` keep blocking every order tool for Claude Code itself.** Claude can only trade by writing a proposal for `cmd/trader` to validate.
- **New entries in `permissions.deny`:** `Edit(internal/trade/limits.go)`, `Edit(config/trading.local.json)`, `Edit(trading/ledger.json)`.
- **CLAUDE.md:** replace "never trade" with the narrower rule: "only `cmd/trader` places orders, within `limits.go`; agents never call order tools directly or edit limits, ledger or guard files."

## Layout

- `cmd/bot` and `internal/bot`: the orchestrator that runs every scheduled job (see `design.md`).
- `internal/trade`: limits, clock, validator, paper fills, ledger, settle (built); real broker and reconciliation (Phase 2).
- `internal/strategy`: the playbook (signals, exits, ranking), shared by the live scanner and the backtester.
- `cmd/trader`: `scan` (includes sync; `-preview` shows signals any time without acting), `sync`, `run`, `settle`, `status`, `stop`, `resume` (resume is for the user only). Exit codes are in its doc comment.
- `cmd/backtest`: the backtest gate; results go into `docs/strategies.md`.
- `trading/cache/`: daily bars, so backtests and scans don't refetch history.
- `config/universe.json` (committed): S&P 100 symbols and their as-of date.
- `trading/` (gitignored): `candidates/`, `proposals/` and `results/` (each `DATE/run-N.json`), `daily/DATE.json`, `log/DATE.jsonl`, `ledger.json`, `STOP`, and `cache/live/` for the trader's bars.
- `.claude/skills/trade-run/`: Claude's decision step for one run (sync, scan, choose from the candidates, write the proposal, run the trader). The bot runs each trade run's sync and scan itself, and starts Claude headless with `/trade-run N` only when there are candidates or positions to decide on; otherwise it records a no-trade proposal on its own. The trader refuses any run outside its 20-minute window.
- `verify-rh-reporter` gains a `trader` feature file (paper mode end to end).

## Risks to keep in view

- Most short-term trading, automated or not, does worse than simply holding an index fund. The SPY comparison in every report keeps that honest.
- Claude can be confidently wrong. The limits exist because the decider is fallible.
- **Backtests flatter.** They use today's S&P 100 for the past (survivorship bias), and real fills differ from modeled ones. Passing the gate is a minimum bar, not a forecast. The paper and live scorecards are the real test.
- **Gaps between reviews.** Stops are checked every 15 minutes during the session, but not overnight, so a stock can gap far below its stop at the open. Same-day buys can't be sold until the next day. That is acceptable at $100.
- **Churn.** More runs mean more chances to trade on noise. The daily buy caps, the one-buy-per-symbol-per-day rule and the no-same-day-round-trip rule bound it. The report should call out any run whose decision reversed an earlier one.
- **Cost.** Three Claude runs a day plus the report use more tokens. Each run should read only what changed since the last one (the scripts-for-repetitive-tasks rule applies).
- **Market orders** can fill worse than the quote. The spread and timing checks limit this; S&P 100 stocks are highly liquid.
- **Taxes.** Gains on positions held under a year are taxed as ordinary income. A wash sale (buying back within 30 days of a loss sale) counts trades in the user's other accounts too.
- **Cash account settlement.** In a cash account, selling and rebuying before the sale settles can cause good-faith violations. The ledger tracks settled cash and buys only with it.
- **The $100 can go to zero.** Treat it as tuition.

## Order parameters (from the server's tool schemas, 2026-12-14)

These were read with `go run ./cmd/reporter schema <tool>`, which lists tool definitions and never calls a tool. Re-check them before Phase 2, since the server can change.

- **Buy (Phase 2):** `place_equity_order` with `symbol`, `side: "buy"`, `type: "market"`, `dollar_amount: "20.00"` (a decimal string), `time_in_force: "gfd"`, `market_hours: "regular_hours"`, and a `ref_id`. Dollar-based orders must be market and gfd, and are regular hours only. The server computes shares from the last trade price.
- **Sell:** the same fields, but `side: "sell"` and `quantity` (up to 6 decimals) instead of `dollar_amount`. Fractional quantities are allowed only on market, gfd, regular-hours orders. The quantity can't exceed the position's `shares_available_for_sells`. Lots are sold FIFO by default.
- **Idempotency:** `ref_id` is unique per logical order and re-sent on retries, so a retry can never place twice. The trader uses `DATE-run-N-order-I`.
- **Pre-check:** `review_equity_order` takes the same fields (no `ref_id`). It returns the quote, `order_checks` alerts (buying power, PDT, halts) and `customer_approval_required`. The trader always reviews first and drops an order whose `order_checks` is non-empty. So `review_equity_order` is required, not optional.
- **With approvals on,** `place_equity_order` doesn't execute: it creates a pending approval for the user. `get_trade_approvals` lists pending approvals, or, given `approval_ids`, returns their state (pending, approved, declined, expired, auto-approved). Pending approvals also expire on their own.
- **Withdraw:** `decline_trade_approval` with `account_number` and `approval_id` clears a pending approval so it won't execute. `cancel_equity_order` with `order_id` cancels an order that is already open (approved but unfilled).
- **Account number:** the approval, decline and tradability tools need the alphanumeric `account_number` from `get_accounts`, not the numeric `rhs_account_number`. The user puts it in `config/trading.local.json`. It stays out of the repo.
- **Fractional eligibility:** `get_equity_tradability` (already on the allow list) checks up to 20 symbols per call for one account. Phase 1 uses it to filter the universe.
- **Server descriptions say to "confirm with the user"** before cancelling or declining. Those words are for chat agents; here the user's approval is this spec plus the in-app setting, and the trader only cancels or declines its own orders.

## Open questions

1. **Extended hours.** Out of scope: regular session only, per the limits.