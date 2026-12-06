package guard

import (
	"strings"
	"testing"
)

func TestKnownDeniedToolsAreDenied(t *testing.T) {
	for _, name := range KnownDenied {
		for _, form := range []string{name, ServerPrefix + name} {
			if got := Decide(form); got != Deny {
				t.Errorf("Decide(%q) = %s, want deny", form, got)
			}
			if err := Check(form); err == nil {
				t.Errorf("Check(%q) = nil, want error", form)
			}
		}
	}
}

func TestUnknownToolsAreDenied(t *testing.T) {
	cases := []string{
		"",
		"   ",
		"place_futures_order", // hypothetical future tool
		"transfer_funds",      // hypothetical future tool
		"GET_EQUITY_QUOTES",   // case must match exactly
		"get_equity_quotes_and_place_order",
		ServerPrefix,
		"mcp__other-server__get_equity_quotes", // wrong server
		"mcp__robinhood-trading__",
	}
	for _, c := range cases {
		if got := Decide(c); got != Deny {
			t.Errorf("Decide(%q) = %s, want deny", c, got)
		}
	}
}

func TestMarketDataIsAllowed(t *testing.T) {
	for _, name := range []string{"get_equity_quotes", ServerPrefix + "get_index_quotes", "  search  "} {
		if got := Decide(name); got != Allow {
			t.Errorf("Decide(%q) = %s, want allow", name, got)
		}
		if err := Check(name); err != nil {
			t.Errorf("Check(%q) = %v, want nil", name, err)
		}
	}
}

func TestAccountDataNeedsApproval(t *testing.T) {
	name := "get_portfolio"
	if got := Decide(name); got != Ask {
		t.Fatalf("Decide(%q) = %s, want ask", name, got)
	}
	if err := Check(name); err == nil {
		t.Fatalf("Check(%q) = nil; unattended code must not read account data", name)
	}
}

// Structural check so that a careless edit cannot slip a mutating tool into
// an allow tier: every non-denied tool must be a getter or one of a short,
// reviewed list of read-only exceptions.
func TestNonDeniedToolsLookReadOnly(t *testing.T) {
	readOnlyExceptions := map[string]bool{"search": true, "preview_scan": true, "run_scan": true}
	for _, name := range append(AllowedTools(), AskTools()...) {
		if !strings.HasPrefix(name, "get_") && !readOnlyExceptions[name] {
			t.Errorf("%q is in an allow tier but is not a get_ tool or a reviewed exception", name)
		}
	}
}

func TestTiersDoNotOverlap(t *testing.T) {
	denied := map[string]bool{}
	for _, n := range KnownDenied {
		denied[n] = true
	}
	for _, n := range AllowedTools() {
		if accountData[n] {
			t.Errorf("%q is in both allow and ask tiers", n)
		}
		if denied[n] {
			t.Errorf("%q is in both allow tier and KnownDenied", n)
		}
	}
	for _, n := range AskTools() {
		if denied[n] {
			t.Errorf("%q is in both ask tier and KnownDenied", n)
		}
	}
}
