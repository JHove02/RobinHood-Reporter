// Package guard decides which Robinhood MCP tools this project may call.
//
// This project is a read-only market reporter. It must never place, modify,
// cancel, or approve a trade, and it must never change account state
// (watchlists, alerts, scans). The policy here is deny-by-default: a tool is
// only callable if it is explicitly listed as read-only below. Any tool the
// Robinhood MCP server adds in the future is denied until a human reviews it
// and adds it to an allow tier.
//
// The same policy is enforced in two places:
//   - cmd/rh-guard, a Claude Code PreToolUse hook, for interactive and
//     headless Claude sessions in this repo.
//   - Any Go code in this module that calls the MCP server must call Check
//     before every tool call.
package guard

import (
	"fmt"
	"strings"
)

// ServerPrefix is how Claude Code names tools from the Robinhood MCP server.
const ServerPrefix = "mcp__robinhood-trading__"

// Decision is the outcome of evaluating a tool name against the policy.
type Decision int

const (
	// Deny means the tool must never be called by this project.
	Deny Decision = iota
	// Ask means the tool is read-only but exposes personal account data, so a
	// human must approve each call in interactive sessions. Unattended runs
	// treat Ask as Deny.
	Ask
	// Allow means the tool is a read-only market-data tool.
	Allow
)

func (d Decision) String() string {
	switch d {
	case Allow:
		return "allow"
	case Ask:
		return "ask"
	default:
		return "deny"
	}
}

// marketData are read-only tools that return public market information.
// Nothing here can move money or change account state.
var marketData = map[string]bool{
	"search":                          true,
	"get_indexes":                     true,
	"get_index_quotes":                true,
	"get_index_historicals":           true,
	"get_equity_quotes":               true,
	"get_equity_historicals":          true,
	"get_equity_technical_indicators": true,
	"get_equity_fundamentals":         true,
	"get_equity_analyst_ratings":      true,
	"get_equity_price_book":           true,
	"get_equity_tradability":          true,
	"get_earnings_calendar":           true,
	"get_earnings_results":            true,
	"get_financials":                  true,
	"get_sec_filing":                  true,
	"get_sec_filing_facts":            true,
	"get_sec_filing_facts_catalog":    true,
	"get_sec_filing_index":            true,
	"get_politician_trades":           true,
	"get_popular_watchlists":          true,
	"get_watchlist_items":             true,
	"get_crypto_quotes":               true,
	"get_currency_pairs":              true,
	"get_option_chains":               true,
	"get_option_instruments":          true,
	"get_option_quotes":               true,
	"get_option_historicals":          true,
	"get_scanner_datapoints":          true,
	"get_scanner_filter_specs":        true,
	"preview_scan":                    true, // evaluates filters without saving anything
	"get_scans":                       true,
	"run_scan":                        true, // runs an already-saved scan; read-only
}

// accountData are read-only tools that expose the user's own brokerage data.
// Reading them cannot trade, but the output is private, so they need a human
// in the loop.
var accountData = map[string]bool{
	"get_accounts":               true,
	"get_portfolio":              true,
	"get_equity_positions":       true,
	"get_crypto_positions":       true,
	"get_option_positions":       true,
	"get_equity_orders":          true,
	"get_crypto_orders":          true,
	"get_option_orders":          true,
	"get_advanced_orders":        true,
	"get_equity_tax_lots":        true,
	"get_pnl_trade_history":      true,
	"get_realized_pnl":           true,
	"get_watchlists":             true,
	"get_option_watchlist":       true,
	"get_alerts":                 true,
	"get_alert_log":              true,
	"get_trade_approvals":        true,
	"get_trade_approval_setting": true,
}

// KnownDenied lists tools that exist on the server today and are deliberately
// blocked. It is documentation and test fixture only: anything not in an
// allow tier is denied whether or not it appears here.
var KnownDenied = []string{
	// Orders: placing, simulating, cancelling.
	"place_equity_order", "place_option_order", "place_crypto_order", "place_advanced_order",
	"review_equity_order", "review_option_order", "review_advanced_order", "preview_crypto_order",
	"cancel_equity_order", "cancel_option_order", "cancel_crypto_order", "cancel_advanced_order",
	// Options exercise.
	"exercise_option", "cancel_option_exercise",
	// Trade approvals.
	"decline_trade_approval",
	// Account state changes.
	"create_watchlist", "update_watchlist", "add_to_watchlist", "remove_from_watchlist",
	"add_option_to_watchlist", "remove_option_from_watchlist",
	"follow_watchlist", "unfollow_watchlist",
	"create_alert", "update_alert", "delete_alert", "mark_alerts_read",
	"create_scan", "update_scan_config", "update_scan_filters",
	// Banking, credit, and upsell flows: not needed for market reports.
	"get_bank_accounts", "get_banking_transactions",
	"get_credit_card_account", "get_credit_transactions",
	"get_crypto_account_onboarding_info",
	"get_limited_margin_upgrade_info", "get_option_level_upgrade_info",
}

// Decide returns the policy decision for a tool. It accepts either the bare
// tool name ("get_equity_quotes") or the Claude Code qualified name
// ("mcp__robinhood-trading__get_equity_quotes"). Names are matched exactly
// (case-sensitive, after trimming whitespace); anything unrecognised is Deny.
func Decide(tool string) Decision {
	name, ok := bareName(tool)
	if !ok {
		return Deny
	}
	switch {
	case marketData[name]:
		return Allow
	case accountData[name]:
		return Ask
	default:
		return Deny
	}
}

// Check returns nil if unattended code may call the tool, and an error
// otherwise. Only Allow passes; Ask is treated as Deny because there is no
// human present to approve it.
func Check(tool string) error {
	if d := Decide(tool); d != Allow {
		return fmt.Errorf("guard: robinhood tool %q is %s for this read-only reporter", tool, d)
	}
	return nil
}

// bareName strips the server prefix. A name qualified for a different MCP
// server is rejected rather than treated as a Robinhood tool.
func bareName(tool string) (string, bool) {
	t := strings.TrimSpace(tool)
	if strings.HasPrefix(t, "mcp__") {
		if !strings.HasPrefix(t, ServerPrefix) {
			return "", false
		}
		t = strings.TrimPrefix(t, ServerPrefix)
	}
	if t == "" {
		return "", false
	}
	return t, true
}

// AllowedTools returns the bare names of every Allow-tier tool.
func AllowedTools() []string { return keys(marketData) }

// AskTools returns the bare names of every Ask-tier tool.
func AskTools() []string { return keys(accountData) }

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
