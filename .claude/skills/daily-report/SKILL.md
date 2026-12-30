---
name: daily-report
description: Write today's educational market recap (and any missed sessions) from Robinhood data.
disable-model-invocation: true
---

# Daily report

Turn Go-generated report skeletons into finished, beginner-friendly recaps. Go owns every number; you own the explanations. The bot (`cmd/bot`) starts this skill headless at 3:35pm CT and at startup, only when a report is missing, and applies the retention rule itself afterwards. Run all commands from the repo root. `go run` exits 1 for any failure and prints the real exit code as `exit status N` on the last line of stderr: the exit codes below refer to that line.

## Steps

1. **Find the sessions to write.** Run `go run ./cmd/reporter missing`. It prints dates oldest first, one per line.
   - No output: nothing to write (weekend, holiday, or already written). Stop.
   - Exit 3: the Robinhood login expired. Run the notify script (step 8) with the message "Robinhood login needed: run `go run ./cmd/reporter login`", then stop.

2. **For each date, oldest first, fetch the data.** Run `go run ./cmd/reporter fetch -date <DATE>`. It prints the report path `reports/<DATE>.md`. Exit 4 (no session) or 5 (already finished): move to the next date.

3. **Read the inputs:** `reports/<DATE>.md` (tables plus `<!-- WRITE: id | guidance -->` placeholders), `reports/<DATE>/data.json` (any number you cite beyond the tables), and `reports/concepts.json` (concepts already taught; create it as `[]` if missing).

   Sanity-check the numbers before writing: SPY's % should be within about 0.3 points of the S&P 500's, and QQQ's within about 0.3 of the Nasdaq-100's. If every ETF, sector and ticker sits near 0% while the indexes moved, the quotes' previous close has rolled forward (see `docs/mcp-research.md`). Stop and fix the fetch on a branch; don't write prose around wrong numbers. On 2026-12-15 an 8:31pm ET fetch showed SPY -0.01% against the S&P 500's -1.30%.

4. **Research the news** with the built-in WebSearch in `standard` mode, sending all searches in one turn. Cover:
   - the day's overall market story;
   - the top and bottom sectors;
   - followed tickers that moved 2% or more;
   - the 3–5 most interesting movers;
   - the followed tickers' upcoming earnings;
   - the concept of the day: choose it first (see the writing rules), then search for a clear explainer of it. This query needs no date.

   Use only free sources. Write one query per company, using its name plus the full date (e.g. "Apple stock December 4 2026"); combined or undated queries mostly return articles from other days. One targeted follow-up batch is fine for a gap that matters. Small-cap movers often have no coverage; record "reason isn't clear" and move on.

   Same-evening and next-day runs: the latest session's news is often not yet indexed under dated queries, and those queries return undated quote pages (Yahoo Finance, Google Finance, Investing.com) instead. Ignore quote pages: they are snapshots from unknown days. So for the most recent session, whenever the run is within about a day of it, cover the overall market story in the first batch with one `extended` query that describes the move in words, with no date, e.g. "Wall Street closes higher Tuesday tech stocks rebound Fed meeting". The dated market query failed on 2026-12-07 and 2026-12-08 (same evening) and for 2026-12-11 (run early on 12-12), and the descriptive query found same-day summaries every time; it also named the big movers' causes (Broadcom) that the dated per-company query missed. Keep the dated per-company queries for everything else, and dated market queries for older catch-up sessions, which did work (2026-12-10).

   For movers on a same-evening or next-day run, also search by description with no date: the company name plus the move and its field, e.g. "Damora Therapeutics shares jump Monday why biotech movers" (`extended`). On 2026-12-14 all seven dated small-cap queries returned only quote pages, while the descriptive ones found same-day articles for all four companies tried. Check the article's date before citing it; "stock soaring today" pages are often weeks old.

   Before searching movers, check each one against the earnings tables in today's and the previous session's `data.json`. A mover that reported after the previous close or before today's open is an earnings reaction, which you can state from the data even when no coverage exists yet. On 2026-12-09 three of the top ten movers (AVAV, CHWY, PLAB) were earnings reactions, and none of their reports had been indexed yet. If the news fills in why, spend searches on that; otherwise give the timing and say the details aren't clear.

   Check the RSI dates in `reports/<DATE>/raw/rsi_0.json`. If `begins_at` is earlier than the report date, Robinhood hasn't published that day's RSI yet: say in the tickers section which session the RSI column is from, and don't describe it as today's.

5. **Write each section** by replacing its placeholder with prose that follows its guidance and the writing rules below. Leave the `changes` placeholder for step 7.

   **Trades (paper).** Run `go run ./cmd/trader settle -date <DATE> -markdown`. Exit 4 means there's no session to settle; any other failure goes in the report as one line. Otherwise add a `## Trades (paper)` section just before the `changes` section: the printed block (account, trades, run decisions, positions, scorecards), then a short plain-English paragraph on what the bot did and why, naming the strategy and the idea behind each trade or skip (all numbers from the block). Before the first trade, one line saying no trade has been made and why (for example, the market filter is off) is enough. This section doesn't count toward the word limit.

6. **Record the concept.** Append `{"date": "<DATE>", "concept": "<name>", "summary": "<one line>"}` to `reports/concepts.json`.

7. **Capture lessons.** Look back over this run for anything that failed, needed a retry, was done by hand more than once, or that the user corrected earlier. Turn each into a lasting fix:
   - a repeated manual step becomes a `reporter` subcommand or other Go code, not a new script;
   - a better process becomes an edit to this skill or to CLAUDE.md.

   Every repo change from this run, including skills and docs, goes through a pull request. Never commit to `main` or merge a PR:
   - Run `gh pr list` first, and skip any lesson an open PR already covers.
   - Create `agent/<topic>` from `main` before editing. Commit with the files named explicitly (`reports/` and `config/` stay out of git) and `go test ./...` passing.
   - Push the branch and open the PR with `gh pr create --base main`, saying what changed and why. Keep followed tickers and account details out of the branch and the PR.
   - Switch back to the branch that was checked out before you started (the bot runs from it, so leaving another branch checked out breaks the next trade run).
   - If the push or PR fails (e.g. `gh` is not logged in), leave the commit on its local branch and say in the report that the PR still needs opening.

   Finally, replace the `changes` placeholder with one line per change and why, with the PR link, or "No changes today."

8. **Verify, then notify.** The report is done when `go run ./cmd/reporter check-report -date <DATE>` exits 0 (no placeholders left; it also warns when the prose is outside 800–1,200 words). Then run:
   `powershell -NoProfile -ExecutionPolicy Bypass -File scripts/notify.ps1 -Title "Market recap ready" -Message "reports/<DATE>.md"`

Old reports are deleted by the bot after this skill finishes (current and previous week kept; `concepts.json` kept forever), so don't delete any.

## Writing rules

- **Reader:** someone learning how markets work. Write in plain English, in short paragraphs, as a patient teacher.
- **Numbers:** every market figure (prices, changes, levels, estimates, market caps) comes from the report tables or `data.json`, rounded as the tables show them. Figures from news articles stay out. Definitional constants are fine (the VIX's 30-day window, RSI's 30/70 levels, the Dow's 30 stocks).
- **Causes:** every claim about *why* something moved carries an inline Markdown link to its source. When the news gives no reason, say the reason isn't clear from available news.
- **Jargon:** define each term in a few words the first time it appears in the report (RSI, ETF, EPS, sector rotation, and so on).
- **Privacy:** discuss followed tickers only through price, news, and the table metrics. Holdings, share counts, and personal gains stay out.
- **Stance:** describe what happened and what it means. Leave buy and sell decisions to the reader.
- **Length:** 800–1,200 words of prose in total.
- **Data notes:** when the `Data notes` block lists a gap, mention it in the affected section.
- **Catch-up reports** (`mode: historical` in `data.json`): write in the past tense and open with one line saying this recap was written after the fact.
- **Concept of the day:** teach one idea the reader has not met in any earlier report. Choose it for how useful it is to a new trader; it does not need to relate to the day's data or news. This rule wins where the placeholder's guidance differs.
  - Prioritize trading jargon (e.g. short selling, bid-ask spread, float), trade-specific ideas (e.g. limit vs. market orders, stop-losses, position sizing), and strategies (e.g. dollar-cost averaging, covered calls, momentum trading).
  - Look it up and link the explainer you relied on. Give a worked example: today's numbers if they fit naturally, otherwise simple round numbers introduced as made up ("say a stock costs $100"), which the Numbers rule allows here.
  - For a strategy, explain how it works, why people use it, and how it can lose money. Teach it without recommending it or applying it to the followed tickers.

  It is new only if it passes all three checks:
  - it is not in `concepts.json`, under any name or as a closer look at an entry there;
  - it is not a term the reports already explain in passing: index, ETF, VIX, sectors, defensive sectors and sector rotation, 52-week range, RSI and oversold/overbought, analyst ratings and price targets, earnings reports, EPS and estimates, guidance, after-hours trading, diversification, internal controls, producer prices;
  - searching `reports/*.md` for it finds no earlier explanation. If it finds one, pick again, and add the term to the list above in step 7 (old reports get deleted, the list stays).
