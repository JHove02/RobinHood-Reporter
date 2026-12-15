# Today page

Today shows the newest finished daily report as a set of sections, each pairing the written explanation with a visual. Above it is a live strip of index levels and followed tickers that the user refreshes by hand. Every metric has a `?` button that explains it in plain English.

## Sub-features

- `today-report` renders the newest finished report: heading `Market recap: <long date>`, the lede, and the sections Big picture, Sectors, Your tickers, Biggest movers, Concept of the day, Tomorrow, Data notes, What I changed and why.
- `today-strip` loads live index levels (SPX, NDX, DJX, VIX) and followed tickers on page load, with an `as of` time.
- `today-refresh` reloads the strip when the user clicks Refresh, without reloading the page.
- `today-help` opens a `?` explainer popover, which links to Concepts when that concept has been taught.
- `today-ticker-link` opens a ticker's detail page from the strip.
- `today-empty` shows `No finished report yet.` when there are no finished reports.
- `today-login` shows the `Robinhood login needed.` banner when live data needs a login.

## How to get to it (user POV)

- Open the dashboard root.
- Click `Market dashboard` (the brand) or `Today` in the top nav from any page.
- From a past report, click `Today →`.

## Driving it with verify.ps1

Preconditions:

- `v doctor` is `HEALTHY` (live data works). `up` with the default or `-fetch` seed, so at least one finished report exists.
- For `today-empty`, a separate run started with `v up -empty`.

- **Open Today.** From another page, click the `Today` nav link: `v open reports`, `v click "nav a[href='/']:not(.brand)"`, `v wait "location.pathname === '/'"`. `v eval "document.querySelector('nav a[aria-current=page]').textContent"` prints `Today`.
- **Report sections.** `v eval "[...document.querySelectorAll('main h2')].map(h => h.textContent.trim().split('?')[0].trim()).join(' / ')"` lists `Right now / Big picture / Sectors / Your tickers / Biggest movers / Concept of the day / Tomorrow / Data notes / What I changed and why`. `v text 'main h1'` reads `Market recap: <weekday, month day, year>`, which matches the newest `reports/<date>.md`.
- **Live strip loads.** `v wait "document.querySelector('#strip-list li .sym')" 30`, then `v text '#strip-list'`. It shows SPX, NDX, DJX, VIX and the run's watchlist (`SPY`, `AAPL`), each with a price and a signed percent, and `v text '#strip-asof'` reads `as of <day>, <time> <zone>`.
- **Refresh.** `v eval "performance.getEntriesByName(location.origin + '/api/strip').length"` prints `1`. `v click '#strip-refresh'`, then `v wait "performance.getEntriesByName(location.origin + '/api/strip').length === 2 && !document.querySelector('#strip-refresh').disabled && !document.querySelector('#strip-list').classList.contains('stale')"`. The strip still lists every symbol, and the page did not reload (`v eval "performance.getEntriesByType('navigation').length"` stays `1`).
- **Help popover.** `v click "button[aria-label='What is Daily change?']"`, then `v eval "document.querySelector(\"button[aria-label='What is Daily change?']\").nextElementSibling.matches(':popover-open')"` prints `true`. `v press Escape` closes it.
- **Ticker link.** `v click "#strip-list a[href='/ticker/SPY']"`, then `v wait "location.pathname === '/ticker/SPY'"`. The heading starts with `SPY`.
- **Empty state.** In a `v up -empty` run, `v open .` then `v text 'main .card'` reads `No finished report yet. Reports appear here after /daily-report runs.` The strip still loads.
- **Proof.** `v shot today` after Refresh, plus the `log.md` lines for the before/after request counts.

## Gotchas

- Quotes cache for one minute, so a second Refresh inside a minute shows the same prices. Prove Refresh by the request count, not by changed numbers.
- The `?` button's accessible name is `What is <term>?`, where the term is the explainer's title. Read `aria-label`s with `eval` before guessing.
- `today-login` cannot be forced without breaking the user's credentials. If `doctor` exits 3, prove the banner is visible (`v eval "!document.querySelector('#login-banner').hidden"`). Otherwise report it as not exercised.
- Today's heading comes from the newest finished report, not today's date. After a weekend it shows Friday.
