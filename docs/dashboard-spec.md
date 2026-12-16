# Dashboard spec

Agreed with the user on 2026-12-06. A local web dashboard that pairs each day's report with charts and live, read-only market data, for learning. The Markdown reports stay as they are.

## Running

- `go run ./cmd/dashboard`, on demand, serving `http://127.0.0.1:8765`.
- Listens on loopback only and rejects requests whose `Host` is not `127.0.0.1:8765` or `localhost:8765` (blocks DNS rebinding).
- Served by the bot (`go run ./cmd/bot`, user decision 2026-12-15; previously started separately). `go run ./cmd/dashboard` still runs it alone, but not while the bot is running (same port).

## Pages

1. **Today**
   - Live strip: index levels and followed tickers, with a Refresh button and no automatic refreshing.
   - The latest report: each section's prose beside its visuals.
     - Big picture: index change cards.
     - Sectors: the 11 sectors as ranked diverging bars.
     - Your tickers: 52-week range bars, RSI gauges, analyst target.
     - Movers and earnings lists.
2. **Reports:** a list of dates. Click one to open that day in the Today layout.
3. **Concepts:** a glossary from `reports/concepts.json`, one anchor per concept.
4. **Ticker detail:** reached by clicking any ticker or by search.
   - Candlestick chart with 1M / 3M / 1Y ranges, plus volume.
   - Fundamentals: P/E, market cap, 52-week range, dividend.
   - Analyst ratings and earnings history (estimate vs actual: beat or miss).
   - Latest RSI and MACD.
5. **Search:** any stock or ETF, via the read-only `search` tool.

## Data

- **Saved:** `reports/DATE.md` (prose), `reports/DATE/data.json`, `reports/concepts.json`, `reports/history/DATE.json`.
- **History:** `reporter fetch` also writes `reports/history/DATE.json`, a copy of `data.json`. The cleanup script never deletes `history/` (about 2.3 MB a year).
- **Live:** calls go through `internal/rhmcp`, so `guard.Check` applies to every one. Only `guard.Allow` tools are used, so no account data and no trading. The connection uses Unattended mode: when the login has expired, the page shows a "login needed" banner and never opens a browser.
- **In-memory cache:**
  - quotes: 1 minute;
  - daily bars and indicators: until the next 4:00pm ET close;
  - fundamentals, analyst ratings, earnings, search: 1 day.
- **Token refresh lock:** Robinhood rotates the refresh token on every refresh, so the reporter and the dashboard must never refresh at once. `rhauth` takes a cross-process lock file, re-reads the credentials, and adopts a token another process just refreshed before refreshing itself.

## Build

- Go standard library `net/http` with Go 1.22 route patterns and `html/template`. Templates and static assets are embedded with `embed`.
- Charts:
  - TradingView **Lightweight Charts**, vendored under `static/` (Apache-2.0; keep its attribution logo on) for price charts;
  - plain HTML and CSS for bars, ranges, and gauges.
- **goldmark** renders report prose. Raw HTML in Markdown stays disabled, so web-sourced text cannot inject markup.
- The theme follows the OS light/dark setting.

## Teaching layer

- Every metric has a **?** popover with a plain-English explanation, linking to the Concepts page when that concept has been taught.
- The first candlestick chart shows a "How to read a candle" primer. It opens automatically the first time, tracked in `localStorage`.

## Status

Built 2026-12-06 and merged to `main`: Today, Reports (list plus each past day in the Today layout, without the live strip), Concepts (A–Z glossary with anchors), Ticker detail, and Search.
