---
name: verify-rh-reporter
description: Prove a RobinHood-Reporter change works by driving the real app the way the user does - the local market dashboard (web UI, headless Edge), the reporter CLI, and the rh-guard hook - and capturing evidence. Use after changing internal/dashboard, internal/report, cmd/reporter, cmd/rh-guard or internal/guard, or when asked to verify, demo or screenshot the app.
---

# Verify RobinHood-Reporter

One helper, `scripts/verify.ps1`, starts a private dashboard instance plus headless Edge, drives them, and writes every step to an evidence log. Feature recipes live in [features/README.md](features/README.md). Read the index, then the feature file you are proving.

## Read-only, always

- The app only reads market data. Never call a Robinhood tool from the MCP server to "check" something; use the helper's `reporter call`, which goes through `guard.Check`. Only ever pass it allow-listed read-only tools: no trading or account-changing tool name, not even to watch the guard refuse it (the auto-mode check blocks that). Prove deny decisions with `hook`, which calls nothing.
- Never run `reporter login`: it opens a browser for the user. If live data needs a login, stop and ask the user to run `go run ./cmd/reporter login`.
- `reporter fetch` writes report files. The helper refuses it unless `-out` is inside the run dir, so it can never touch `reports/`.
- If a guard blocks a call, stop and tell the user (CLAUDE.md).

## Invoking the helper

From the repo root, in Bash or PowerShell:

```
powershell -NoProfile -ExecutionPolicy Bypass -File .claude/skills/verify-rh-reporter/scripts/verify.ps1 <command> [args]
```

In Bash, define `v() { powershell -NoProfile -ExecutionPolicy Bypass -File .claude/skills/verify-rh-reporter/scripts/verify.ps1 "$@"; echo "[exit $?]"; }` once per command line, then run `v open reports`. Run it with no command to list the commands.

- **Paths.** Write dashboard paths without a leading slash: `open reports`, `open ticker/SPY`, `open .` for Today. Git Bash rewrites `/x` into a Windows path; the helper detects that and fails with a hint.
- **Quoting.** Inside JS and CSS arguments prefer single quotes: `"document.querySelector('#chart-status').textContent"`. From Bash, double quotes escaped as `\"` also pass. From the PowerShell tool, PowerShell 5.1 strips embedded double quotes, so use single quotes only.
- **Exit codes.** `0` ok, `1` failure. `doctor` exits `3` when Robinhood login is needed. `reporter` and `hook` exit with the child's own code (reporter: `3` login needed, `4` no session that date, `5` finished report exists).

## Launch

```
v up            # copy the user's finished reports into the run (default)
v up -fetch     # seed from nothing: run reporter fetch into the run dir
v up -empty     # no reports at all (empty-state journeys)
```

`up` builds `cmd/dashboard`, `cmd/reporter` and `cmd/rh-guard` into `.verify/runs/<run>/bin`. It seeds `.verify/runs/<run>/reports` and writes a neutral watchlist (`SPY`, `AAPL`) so the user's tickers stay out of the live strip. It then starts the dashboard on a free loopback port and headless Edge with its own profile and a free DevTools port. It returns once `GET /` serves the `Market dashboard` page and DevTools answers. It prints the run id, the URL and the evidence dir. If `reports/` has no finished report, `up` falls back to `-fetch`. A fetched skeleton has its `<!-- WRITE: -->` placeholders replaced with `Verification scaffold: placeholder prose.`, only inside the run dir, so the dashboard treats it as finished. If the fetch needs a login, `up` starts empty and says so.

One run per checkout at a time: `up` refuses while `.verify/current.json` names a run. Never drive the user's own dashboard on port 8765; it is not yours.

## Doctor

`v doctor` is read-only. Run it after `up` and whenever anything looks off. It checks that:

- the dashboard process is ours and alive, and owns its port;
- `GET /` returns 200 with the brand;
- a foreign `Host` header gets 403 (the DNS-rebinding guard);
- the build matches the current source;
- DevTools answers;
- `/api/strip` returns live data.

`STALE` means the Go code or templates changed after `up`: run `down` and `up` again before proving anything.

## Drive

Browser commands act on the one headless tab. Every one waits for its own result.

| Command | Does |
| --- | --- |
| `open <path>` | Navigate and wait for the load event. Prints URL, HTTP status and title. |
| `wait '<js>' [sec]` | Poll until the JS condition is true (default 30s). Use it after every action that loads data or navigates. Never use a fixed sleep. |
| `click '<css>'` | Real mouse press at the element's center. Fails if the element is missing, hidden, or covered (for example by an open popover). |
| `type '<css>' '<text>'` | Click the field, select its contents, insert text. |
| `press Enter\|Escape\|Tab` | Key press (Enter submits a focused form). |
| `text '<css>'` / `eval '<js>'` | Read what the user sees / any page value. |
| `http <path> <name> [host]` | Plain GET with curl, for status codes and the Host check. |
| `reporter <args>` | Run the built reporter (`check`, `call <tool> '<json>'`, `missing`, `fetch -out <run dir>/...`). |
| `hook <tool>` / `hook -raw '<text>'` | Feed rh-guard a PreToolUse payload. |

Stable handles in this app: element ids (`#strip-refresh`, `#strip-list`, `#strip-asof`, `#chart`, `#chart-status`, `#chart-legend`, `#candle-primer`, `#login-banner`), `aria-label`s (`Search a stock or ETF`, `Search`, `Chart range`, `What is <term>?`), `data-range='1M|3M|1Y'`, `aria-pressed`, `aria-current='page'` on the active nav link, nav links by `href`, and section `h2` text. Prefer those to positions or styling classes.

To see that a click triggered a request, count `performance.getEntriesByName(location.origin + '/api/strip').length` before and after.

## Evidence

Everything lands in `.verify/evidence/<run>/` (gitignored), which survives `down`:

- `log.md`: every command and its result, in order;
- `NN-<name>.png` from `shot`, `NN-<name>.html` from `dom`, `NN-<name>.http.txt` from `http`;
- `NN-reporter-*.txt` and `NN-hook-*.txt`: command line, stdin, exit code, stdout and stderr.

Use `v note '<assertion>'` to record what a check proved.

Proof standards:

- Drive the user's path: click the nav link, type in the search box. Do not just `open` the end URL or call `/api/*` when a user would click.
- Capture the action and the state after it: before/after values, a `shot` of the result.
- For the reporter, prove side effects by reading the written files in the run dir, not by trusting stdout.
- Live data is real market data and changes. Assert on shape and behavior (prices present, counts, statuses), not exact numbers, unless they come from a seeded report.
- Screenshots of seeded `up` runs show the user's real report, including their tickers. Keep evidence local; never paste it into PRs, fixtures or external services.

## Cleanup

`v down` kills only the dashboard and Edge process trees that `up` started (matched by pid and start time). It deletes `.verify/runs/<run>/` and clears `.verify/current.json`. It never deletes evidence. Run it after every run, including failed ones. Old evidence folders can be deleted by hand once no longer needed.

## Gotchas

- Robinhood rotates the refresh token on every refresh. `rhauth` locks across processes, so the run's dashboard, the reporter and the user's own dashboard can refresh safely side by side. Still, do not hammer live endpoints in loops.
- Quotes cache for 1 minute in the dashboard: a second Refresh within a minute re-renders the same numbers. Prove the click by the request count and the re-enabled button, not by changed prices.
- `go run` rewrites non-zero exit codes to 1. The helper runs built binaries, so the reporter's 3/4/5 codes are real.
- The candle primer pops open on the first ticker page per Edge profile (`localStorage.seenCandlePrimer`). A new `up` has a fresh profile, so it shows again. It does not cover the range buttons at 1280px. If a `click` ever reports "covered", an open popover is the usual cause: `press Escape` and retry.
