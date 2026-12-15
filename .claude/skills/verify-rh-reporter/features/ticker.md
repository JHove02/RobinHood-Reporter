# Ticker detail

The ticker page explains one stock or ETF: live price and change, a candlestick price chart with volume and 1M/3M/1Y ranges, key numbers (P/E, market cap, 52-week range, dividend), momentum (RSI, MACD), analyst ratings and earnings history. The first visit shows a "How to read a candle" primer.

## Sub-features

- `ticker-head` shows the symbol, name, price and signed change.
- `ticker-chart` loads 3M of daily candles on open; `#chart-status` reads `<n> trading days. Each candle is one day.`
- `ticker-range` switches to 1M or 1Y on click, updating `aria-pressed` and the candle count.
- `ticker-primer` opens the candle primer automatically on first visit, and on demand with `How to read a candle`.
- `ticker-facts` shows Key numbers, Momentum, Analysts and Earnings history cards.
- `ticker-bad-symbol` answers 400 `bad symbol` for an invalid symbol.

## How to get to it (user POV)

- Click a ticker in the live strip on Today, or in a search result.
- Search an exact ticker in the header search box (redirects straight here).

## Driving it with verify.ps1

Preconditions:

- `v doctor` is `HEALTHY`: everything on this page is live data.

- **Reach it by search.** `v open .`, `v type "input[aria-label='Search a stock or ETF']" 'SPY'`, `v press Enter`, `v wait "location.pathname === '/ticker/SPY'"`. `v text 'main h1'` starts with `SPY`.
- **Chart loads.** `v wait "/trading days/.test(document.querySelector('#chart-status').textContent)" 30`. `v text '#chart-status'` reads about 60-65 trading days for 3M. `v eval "document.querySelector(\"[data-range='3M']\").getAttribute('aria-pressed')"` prints `true`.
- **Primer on first visit.** `v eval "document.querySelector('#candle-primer').matches(':popover-open')"` prints `true` on a fresh run. `v press Escape` closes it.
- **Switch range.** `v click "[data-range='1Y']"`, then `v wait "document.querySelector(\"[data-range='1Y']\").getAttribute('aria-pressed') === 'true' && /trading days/.test(document.querySelector('#chart-status').textContent)"`. `v text '#chart-status'` reads about 250 trading days. Repeat with `1M` (about 20-23).
- **Primer on demand.** `v click "button[popovertarget='candle-primer']"`, then the popover check above prints `true`.
- **Fact cards.** `v eval "[...document.querySelectorAll('main h2')].map(h => h.textContent.trim().split('?')[0].trim()).join(' / ')"` includes `Price history`, `Key numbers`, `Momentum`, `Analysts`, `Earnings history`. `v text '.facts'` shows P/E, market cap and dividend values or `n/a`.
- **Bad symbol.** `v http ticker/BAD%21 bad-symbol` gives status 400 and `bad symbol`.
- **Proof.** `v shot ticker-1y` after switching range.

## Gotchas

- The primer opens only once per browser profile (`localStorage.seenCandlePrimer`). Each `up` has a fresh profile, so the first ticker page of a run shows it, and later ones do not.
- ETFs such as SPY have no P/E or analyst ratings; those cards show `n/a` or are omitted. Use a large-cap stock such as `AAPL` to prove `ticker-facts` fully.
- Chart data comes from `/api/bars`, which caches daily bars until the next 4:00pm ET close. Counts are trading days, so holidays shift them by a day or two.
- Per-card errors appear as a `.banner.warn` above the chart. A page with warnings did not fully prove the feature.
