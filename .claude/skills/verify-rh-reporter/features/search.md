# Search

Search finds any stock or ETF by company name or ticker through the read-only `search` tool. An exact ticker goes straight to its detail page; a name shows a result list; a query with no matches says so.

## Sub-features

- `search-header` submits the header search box from any page.
- `search-page` submits the larger box on `/search`, which keeps the query.
- `search-results` lists matches as `<SYMBOL> <name>` links to `/ticker/<SYMBOL>`.
- `search-exact` redirects an exact ticker match to its detail page.
- `search-none` shows `No matches for “<query>”.`

## How to get to it (user POV)

- Type in `Search a stock or ETF` in the header and press Enter.
- On the search results page, edit the query in the `Search` box and click `Search` or press Enter.

## Driving it with verify.ps1

Preconditions:

- `v doctor` is `HEALTHY` (search is live).

- **Header search by name.** `v open .`, `v type "input[aria-label='Search a stock or ETF']" 'apple'`, `v press Enter`, `v wait "location.pathname === '/search'"`. `v eval "location.search + ' | ' + document.querySelectorAll('ul.results li').length"` prints `?q=apple | <n>` with n ≥ 1. `v text 'ul.results li:first-child'` reads `AAPL Apple`.
- **Open a result.** `v click "ul.results a[href='/ticker/AAPL']"`, `v wait "location.pathname === '/ticker/AAPL'"`.
- **Exact ticker.** From any page, type `SPY` in the header box and press Enter. `v wait "location.pathname === '/ticker/SPY'"` (no results page in between).
- **Page search box.** `v open search?q=apple`, `v type "input[aria-label='Search']" 'microsoft'`, `v click "form.search.big button[type='submit']"`, `v wait "location.search === '?q=microsoft'"`. The results include `MSFT`.
- **No matches.** Search `zzzzqqqq` from the header. `v text 'main .card p.muted'` reads `No matches for “zzzzqqqq”.`
- **Proof.** `v shot search-apple` on the results page.

## Gotchas

- `type` selects the field's contents first, so the page box (pre-filled with the last query) is replaced, not appended to.
- An exact match is case-insensitive: `spy` also redirects.
- Search results are cached for a day per query, so a repeated query does not call Robinhood again.
- If login is needed, the search page shows the login banner and no results; that is not a `search-none` pass.
