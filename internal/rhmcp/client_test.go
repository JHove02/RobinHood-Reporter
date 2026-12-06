package rhmcp

import (
	"context"
	"testing"
)

// A Client with no session would panic on any network use, so these calls
// returning an error proves the guard rejects them before anything is sent.
func TestCallRefusesNonAllowedToolsBeforeNetwork(t *testing.T) {
	c := &Client{}
	for _, tool := range []string{
		"place_equity_order",
		"mcp__robinhood-trading__place_crypto_order",
		"cancel_equity_order",
		"get_portfolio", // ask tier: never unattended
		"brand_new_tool",
	} {
		if _, err := c.Call(context.Background(), tool, nil); err == nil {
			t.Errorf("Call(%q) succeeded; want guard error", tool)
		}
	}
}
