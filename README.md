# RobinHood-Reporter

Daily educational market reports generated from Robinhood market data via the Robinhood MCP server, written in Go.

**This project is strictly read-only. It never places trades.** See [CLAUDE.md](CLAUDE.md) for the guardrails and [docs/mcp-research.md](docs/mcp-research.md) for what data is available.

## Getting started

1. `go run ./cmd/reporter login`: one-time Robinhood login in your browser. Credentials are stored in `%APPDATA%\robinhood-reporter`, not in the repo.
2. Put the tickers you want to follow in `config/watchlist.local.json` (gitignored): `{"symbols": ["AAPL", "MSFT"]}`.
3. Run `go run ./cmd/bot` and leave it running (or `go run ./cmd/bot install` to start it at every logon). It writes a report to `reports/DATE.md` after each weekday close and runs the paper trader. `go run ./cmd/bot schedule` shows what runs when.
4. To browse reports and live prices, run `go run ./cmd/dashboard` and open http://127.0.0.1:8765; stop it when you're done.

See [docs/design.md](docs/design.md) for how it works.

## Development

```sh
go test ./...
go vet ./...
```

## Guardrails at a glance

- `internal/guard`: deny-by-default allowlist of read-only Robinhood MCP tools.
- `cmd/rh-guard`: Claude Code `PreToolUse` hook that blocks any Robinhood tool not on the allowlist.
- `.claude/settings.json`: explicit deny rules for every trading and account-changing tool.
