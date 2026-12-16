# Strategy playbook (draft)

Agreed with the user on 2026-12-15. This is part of the [trading spec](trading-spec.md): every trade must come from a strategy in this playbook. Nothing here is built yet.

## Rules for every strategy

- **Code finds the trade, Claude picks it.** At each run, `cmd/trader scan` evaluates every enabled strategy on the universe. It writes `trading/candidates/DATE/run-N.json`: each live signal with its strategy, symbol, the numbers that triggered it, and its stop, target and time limit. Claude chooses from that list or passes. Claude may skip a signal for a stated reason (news, concentration, a better candidate) but can never buy something without a live signal. The trader re-checks the signal when it validates the order and rejects it if the signal is gone.
- **Exits are binding.** Each position keeps the strategy and exit levels it was bought with. The trader checks exits during every run's sync and sells by itself when a stop, time limit or exit signal fires. Claude may sell *earlier* with a stated reason (logged as a discretionary exit), but can't hold past a fired exit.
  - Stops are checked at runs, not placed at Robinhood: stop orders take whole shares only, and the bot holds fractional shares. A gap between runs can therefore fill a stop well below its level.
  - A position bought today can't be sold until the next trading day (the no-same-day-round-trip rule). If its stop fires the same day, it sells at the next day's run 1.
- **Market filter.** No new buys in any strategy while SPY closes below its 200-day simple moving average. Open positions still follow their own exits.
- **Earnings blackout.** No new buys in a stock that reports earnings within the next 3 trading days, except in the post-earnings strategy, which trades after the report.
- **Allocation.** At most 2 open positions per strategy ($50 of the $100), so no single strategy takes the whole budget. Orders stay at most $25.
- **Textbook parameters, not tuned ones.** Each strategy uses the published, commonly cited parameters below. Tuning parameters to fit the past makes a backtest look better than the future will be. A parameter change counts as a new strategy version and must pass the backtest gate again.
- **Signals during market hours.** Strategies are defined on daily closes. During a run, the live price stands in for today's close (run 3, at 2:15pm CT, is closest to it). The paper record shows how much that approximation costs.

## The four strategies

Parameters are in trading days. RSI, SMA and ATR come from `get_equity_technical_indicators` or are computed from split-adjusted daily bars (`get_equity_historicals`).

### 1. Buy the dip in an uptrend (`dip`)

- **Concept:** mean reversion. Strong stocks that drop sharply for a few days tend to bounce back.
- **Buy:** close > SMA(200), and RSI(2) < 10.
- **Sell:** close > SMA(5) (the bounce came), or after 10 days, or a stop at entry − 3 × ATR(14).
- **Rank** candidates by lowest RSI(2).
- **Source:** Larry Connors' RSI(2) strategy.

### 2. Breakout to new highs (`breakout`)

- **Concept:** trend following. Stocks making new highs tend to keep going; let winners run and cut losers.
- **Buy:** close ≥ the highest close of the previous 55 days.
- **Sell:** close < the lowest low of the last 20 days, or a stop at entry − 2 × ATR(20). No time limit.
- **Rank** candidates by the size of the breakout over the 55-day high, in ATRs.
- **Source:** the Turtle Traders' 55/20-day channel breakout (Donchian channels).

### 3. Momentum rotation (`momentum`)

- **Concept:** relative strength. Stocks that beat the market over months tend to keep beating it for a while.
- **Score:** return from 126 days ago to 21 days ago (6-month momentum, skipping the latest month, which tends to reverse).
- **Buy:** at the first run of each week, the top 2 by score that the strategy doesn't already hold, if their score is positive.
- **Sell:** at the weekly check, if a holding falls out of the top 10 or its score turns negative. At any run, a stop at entry − 15%.
- **Source:** Jegadeesh and Titman (1993), "12-1"/"6-1" momentum.

### 4. Post-earnings drift (`pead`)

- **Concept:** post-earnings announcement drift. After a clear earnings beat, prices tend to keep drifting in the same direction for weeks.
- **Buy:** the session after a report (by the gap day's close) where:
  - actual EPS > estimate;
  - the gap day opened ≥ 2% above the prior close;
  - the gap day closed above its open (the gain held).
- **Sell:** after 20 days, or if the price closes below the gap day's low.
- **Source:** Ball and Brown (1968), Bernard and Thomas (1989).
- **Gate exception (user, 2026-12-15):** `get_earnings_results` returns only the trailing 8 quarters, so this strategy is backtested on the roughly 2 years available (about 700 S&P 100 reports) instead of from 2010.
  - The other criteria still apply: at least 100 trades, positive expectancy after slippage, and a worst drop no deeper than SPY's.
  - The two-halves check uses each year of the 2 years.
  - It is enabled only after the user reviews those results and signs off in this file.
  - Its live scorecard is watched more closely: the report flags it as "short backtest" until it has 20 closed trades.

## How "good" is decided

### Before trading: the backtest gate

`go run ./cmd/backtest -strategy NAME` replays the strategy on daily bars from 2010 to the latest close, for the current S&P 100 plus SPY. It uses the same rules as live trading, with fills at the signal day's close plus 0.10% slippage each way. It produces trade count, win rate, average win, average loss, expectancy (average profit per trade), total return, and worst peak-to-trough drop, next to buy-and-hold SPY.

A strategy may trade (paper or real) only if all of these hold:

- at least 100 trades;
- expectancy above zero after slippage;
- its worst drop is no deeper than SPY's over the same period;
- it passes on both halves separately (2010–2018 and 2019 onward), so one lucky stretch can't carry it.

Results are written into this file under each strategy, with the date and the code version.

Caveat: using today's S&P 100 list for the past is *survivorship bias*: it leaves out companies that fell out of the index, which flatters every long strategy. The gate is a minimum bar, not a forecast.

### While trading: the scorecard

- **Journal.** Every trade records strategy, signal values, entry, exit, exit reason (stop, target, time, signal, discretionary) and profit.
- **Scorecard.** The daily report shows each strategy's open positions and its running scorecard: trades, win rate, average win and loss, and expectancy. It compares each strategy with SPY over the same holding periods. Discretionary exits and skipped signals are scored separately, showing whether Claude's judgment added anything over the rules.
- **Automatic switch-off.** When a strategy has 20 or more closed trades and negative expectancy, code disables it for new buys. Only the user can re-enable it.

## Adding a strategy

Claude may propose a new strategy, or a new version of one, as a pull request. The PR carries the rules in this format, the concept it teaches, its source, and backtest results that pass the gate. It's used only after the user merges it. Automated runs follow the usual `agent/<topic>` branch rule.

