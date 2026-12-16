# Reports and Concepts

Reports lists every saved daily recap, newest first, with its one-line summary, the S&P 500 move and that day's concept. Opening one shows that day in the Today layout, without the live strip, with links to the previous and next days. Concepts is an A-Z glossary of every concept of the day, each with its own anchor and a link back to the full explanation.

## Sub-features

- `reports-list` lists finished reports newest first, each with long date, intro, S&P 500 change and concept link.
- `reports-open` opens one day at `/reports/<date>` in the Today layout, without the live strip.
- `reports-nav` moves between days with `← <prev>`, `All reports` and `<next> →` (or `Today →` on the newest).
- `reports-missing` answers 404 `no finished report for <date>` for a date without a finished report, and 400 `bad date` for a malformed one.
- `concepts-list` lists concepts A to Z from `reports/concepts.json`, each `div.concept` with an id slug.
- `concepts-link` jumps from a report's concept link to the glossary anchor, and from the glossary to `/reports/<date>#concept`.

## How to get to it (user POV)

- Click `Reports` or `Concepts` in the top nav.
- On Reports, click a date; on a past report, click `All reports`.
- Click `Concept of the day: <name>` under a report in the list, or `Learn more in Concepts →` inside a `?` popover.

## Driving it with verify.ps1

Preconditions:

- `v up` (default seed) with at least two finished reports, and `concepts.json` present. `v doctor` prints the seed count.

- **Open the list.** `v open .`, `v click "nav a[href='/reports']"`, `v wait "location.pathname === '/reports'"`. `v eval "[...document.querySelectorAll('.report-list-head a')].map(a => a.getAttribute('href')).join(' ')"` lists `/reports/<date>` links in descending date order, one per seeded report.
- **Open a day.** `v click ".report-list li:nth-child(2) .report-list-head a"`, `v wait "location.pathname.startsWith('/reports/2')"`. `v text 'main h1'` matches that date. `v eval "!!document.querySelector('#strip-list')"` prints `false` (no live strip).
- **Prev/next.** `v text "nav[aria-label='Other reports']"` shows `← <older date>`, `All reports`, and `<newer date> →`. Click the newer link (`v click "nav[aria-label='Other reports'] a:last-child"`) and wait for the path to change. On the newest day the last link reads `Today →`.
- **Missing and malformed dates.** `v http reports/2001-01-01 missing-report` gives status 404 and `no finished report for 2001-01-01`. `v http reports/yesterday bad-date` gives status 400 and `bad date`.
- **Glossary.** `v click "nav a[href='/concepts']"`, wait for `/concepts`. `v eval "[...document.querySelectorAll('.concept dt')].map(d => d.textContent).join(' | ')"` is sorted A to Z (case-insensitive), with one entry per object in the seeded `concepts.json`.
- **Concept round trip.** From Reports, `v click ".report-list li:first-child a[href^='/concepts#']"`, then `v wait "location.hash.length > 1 && !!document.getElementById(location.hash.slice(1))"`. Then `v click "#<that slug> a[href$='#concept']"` and wait for `location.pathname` to be that report's path; `v eval "document.getElementById('concept').getBoundingClientRect().top < 200"` is true.
- **Proof.** `v shot reports-list`, and `v shot concepts`.

## Gotchas

- Reports are kept for the current and previous week only (the bot's `report.Cleanup`). A date from earlier returns 404 even though `reports/history/` still has its data. That is intended.
- A report counts only once it is finished (no `<!-- WRITE:` placeholders). A skeleton from a fresh `reporter fetch` is invisible until filled. `up -fetch` fills placeholders with scaffold prose only inside the run dir.
- Concepts whose report was cleaned up show no `Read the full explanation` link.
