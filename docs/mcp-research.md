# Robinhood MCP research

Findings from probing the `robinhood-trading` MCP server on 2026-12-06 (a Sunday; the latest session was Friday 2026-12-04).

## Connection and auth

- Endpoint: `https://agent.robinhood.com/mcp/trading` (streamable HTTP). Unauthenticated calls return `401` with `WWW-Authenticate: Bearer resource_metadata=...`.
- Standard MCP OAuth 2.1 (from `/.well-known/oauth-authorization-server/mcp/trading`):
  - Dynamic client registration: `https://agent.robinhood.com/oauth/trading/register`
  - Authorize: `https://robinhood.com/oauth` (browser login), PKCE `S256` only
  - Token: `https://api.robinhood.com/oauth2/token/`, public client (`token_endpoint_auth_methods_supported: none`)
  - Grants: `authorization_code`, `refresh_token`, so a one-time browser login can be followed by unattended runs.
  - Only scope: `internal`. **There is no read-only scope**, so a token can do anything the agent can, including trading.
- **Verified 2026-12-06:** dynamic registration accepts our own Go client with loopback redirect `http://127.0.0.1:47823/callback` (`internal/rhauth`). Login via `go run ./cmd/reporter login`; unattended health check via `go run ./cmd/reporter check` (exit 3 = browser login needed).
- Access tokens lasted about 5–9 days. **Refresh tokens rotate on every refresh**, so the newest one must be persisted each time (`persistingSource` does this; a forced-expiry refresh was tested end to end).
- Credentials live in `%APPDATA%\robinhood-reporter\credentials.json`, outside the repo and OneDrive.
- The server listed 87 tools at first login, all classified by `internal/guard`.

## Account safety facts

- Exactly one brokerage account is agent-enabled (`get_accounts` → `agentic_allowed`). The others are read-only to the agent.
- On 2026-12-06 that account initially had `human_must_approve_trades: false`. The user turned trade approvals on in the Robinhood app the same day (verified 21:06Z), so any order now waits for in-app approval. Only the user can change this setting; the repo guardrails stay the primary boundary regardless.

## Useful read-only tools for a daily report

| Need | Tool | Notes |
|---|---|---|
| Index levels | `get_indexes` → `get_index_quotes` | SPX, NDX, DJX (Dow at 1/100 scale), VIX available. **RUT is restricted.** Quote has `value` only, with no previous close; use `get_index_historicals` (needs index UUID, interval required) for daily change. |
| Stocks/ETFs | `get_equity_quotes` | `last_trade_price` plus `last_non_reg_trade_price` (after hours); daily change uses `adjusted_previous_close`; `close.price` is the official settled close. Above 20 symbols, `closes` is omitted. |
| Sectors | `get_equity_quotes` on sector ETFs | XLK, XLF, XLE, XLV, etc. work as a sector proxy. |
| Price history | `get_equity_historicals` | OHLCV; auto interval; 75 symbols per call with an explicit interval. Current day's bar only appears after close. |
| Technicals | `get_equity_technical_indicators` | Computed server-side: RSI, MACD, SMA/EMA, Bollinger, ATR, VWAP, and more. Up to 10 symbols; `output: latest` keeps responses small. Good for "concept of the day". |
| Fundamentals | `get_equity_fundamentals` | P/E, P/B, market cap, 52-week range, dividends, company profile. 20 symbols max. |
| Analyst views | `get_equity_analyst_ratings` | Price targets, buy/hold/sell counts. 75 symbols. |
| Earnings | `get_earnings_calendar` | Up to 31-day window; `filter: high_market_cap` for >$1B names; `eps.actual == null` means not yet reported. `get_earnings_results` per symbol for surprise history. |
| Movers/popular | `get_popular_watchlists` → `get_watchlist_items` | Curated lists include "Daily movers", "100 most popular", "Trending stocks", and "Upcoming earnings". Items have no prices; quote them separately. |
| Screens | `preview_scan`, `get_scanner_datapoints` | Ad-hoc screens without saving anything. |
| Crypto | `get_crypto_quotes` | e.g. BTC-USD. |
| Other | `get_politician_trades` (needs a name or symbol; disclosures lag up to 45 days), `get_sec_filing*`, `get_financials`, options chains/quotes |

## Gaps

- **No news or headlines tool**, so the MCP alone cannot explain *why* something moved.
- No economic calendar (CPI, jobs report, Fed meetings).
- Each response includes a `guide` field with interpretation rules (e.g. use the fresher of regular vs. after-hours price). Honor these when rendering.

## Data quirks

- **`previous_close` rolls forward between sessions.** Late on the weekend (seen Sunday 2026-12-06 evening), `get_equity_quotes` already reports `previous_close_date` equal to the last session itself, so `adjusted_previous_close` is Friday's own close and "change vs previous close" is meaningless until the next open. Detect it (`previous_close_date` == ET date of `venue_last_trade_time`) and compare the settled `previous_close` with the prior daily bar instead. The dashboard does this (`internal/dashboard/market.go`). It also happens on weekday evenings: at 8:31pm ET on 2026-12-15 every quote already had `previous_close_date` = 2026-12-15, so live reports showed about 0% for all ETFs, sectors, tickers and movers. `internal/report` now takes the settled `previous_close` as the price and the prior close from daily bars when `previous_close_date` >= the report date.
- **Last trade vs official close.** `last_trade_price` is the last regular-session print; the official settled close can differ by a few cents. The `guide` says to use the official close for "yesterday's close". `internal/report` still uses `last_trade_price` for live-mode moves (about 0.1 point off on big days).
- **`end_time` includes the bar that begins on it.** Daily bars begin at `00:00Z` on the session date, so `get_equity_technical_indicators` with `output: latest` and `end_time` = date+1 returns the *next* session's value. On 2026-12-10 this put 12-11's RSI in a catch-up report. Use `end_time` = the report date, or filter by `begins_at`; `internal/report/fetch.go` does both (`lastOnOrBefore`).
- **The day's RSI bar can arrive hours after the close.** `get_equity_technical_indicators` still returned the previous session's daily bar at 6:19pm ET on 2026-12-07 and 2026-12-14 and at 6:50pm ET on 2026-12-09, but had the same-day bar at 7:13pm ET on 2026-12-08. Compare `begins_at` with the report date before calling a value today's.

## Sample: Friday 2026-12-04 close

SPY 728.14 (prev 739.18, −1.5%), QQQ 654.56 (prev 672.16, −2.6%), DIA −0.8%, IWM −0.3%, XLK −3.8%, XLV +1.6%. VIX 21.67. SPY daily RSI(14) 44.7. That's a tech-led selloff with rotation into healthcare: the kind of day an educational report should explain.
