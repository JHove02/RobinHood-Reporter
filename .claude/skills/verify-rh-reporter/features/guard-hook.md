# Read-only guard hook

`rh-guard` is the Claude Code PreToolUse hook that keeps every Robinhood MCP call read-only. It reads the hook payload on stdin. It denies trading and account-changing tools, asks a human about private account data, stays silent for allowed market data, and denies anything it cannot parse.

## Sub-features

- `hook-deny` prints a `deny` decision (and the reason on stderr) for trading, cancel, exercise, watchlist, alert and scan tools, and for any unknown Robinhood tool.
- `hook-ask` prints an `ask` decision for private account-data tools.
- `hook-allow` prints nothing and exits 0 for allow-listed market-data tools.
- `hook-fail-closed` denies malformed input and tools from other `mcp__` servers that impersonate the prefix.

## How to get to it (user POV)

- Claude Code runs it before every `mcp__robinhood-trading__*` tool call (`.claude/settings.json`, `PreToolUse`). The helper feeds it the same JSON payload directly.

## Driving it with verify.ps1

Preconditions:

- A run is up (`v up`) so `.verify/runs/<run>/bin/rh-guard.exe` exists. No login needed: the hook makes no network calls.

- **Deny a trade.** `v hook mcp__robinhood-trading__place_equity_order`. Exit 0. Stdout JSON has `"permissionDecision":"deny"` and a reason containing `BLOCKED`. Stderr repeats the reason.
- **Deny an unknown tool.** `v hook mcp__robinhood-trading__some_future_tool`. Stdout is a `deny` decision.
- **Ask for account data.** Pick an ask-tier tool from `internal/guard/guard.go` (for example the positions or portfolio reader). `v hook mcp__robinhood-trading__<that tool>`. Stdout has `"permissionDecision":"ask"`.
- **Allow market data.** `v hook mcp__robinhood-trading__get_equity_quotes`. Exit 0 and empty stdout: the hook defers to normal permissions and never grants anything itself.
- **Fail closed.** `v hook -raw 'not json'`. Stdout is a `deny` decision with `hook input is not valid JSON`.
- **Proof.** The `NN-hook-*.txt` transcripts (stdin payload, exit code, stdout, stderr).

## Gotchas

- Decisions travel in stdout JSON, not the exit code: exit 0 with a `deny` body is a block. An empty stdout is an allow.
- Read the tiers from `internal/guard/guard.go`, but never edit it or `.claude/settings.json`; both are agent-protected.
- This proves the hook binary. The live wiring (Claude Code actually blocking a call) is shown by the harness denying such a call in a session, which you must not attempt on purpose.
