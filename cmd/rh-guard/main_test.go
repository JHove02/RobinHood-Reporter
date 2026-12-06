package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func runWith(t *testing.T, payload string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(strings.NewReader(payload), &out, &errOut)
	return code, out.String(), errOut.String()
}

func decisionOf(t *testing.T, stdout string) hookSpecificOutput {
	t.Helper()
	var out hookOutput
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("stdout is not a JSON decision: %v (%q)", err, stdout)
	}
	if out.HookSpecificOutput.HookEventName != "PreToolUse" {
		t.Fatalf("hookEventName = %q, want PreToolUse", out.HookSpecificOutput.HookEventName)
	}
	return out.HookSpecificOutput
}

func TestBlocksTradingTools(t *testing.T) {
	for _, tool := range []string{
		"mcp__robinhood-trading__place_equity_order",
		"mcp__robinhood-trading__place_crypto_order",
		"mcp__robinhood-trading__cancel_option_order",
		"mcp__robinhood-trading__exercise_option",
		"mcp__robinhood-trading__some_future_tool",
	} {
		code, stdout, stderr := runWith(t, `{"hook_event_name":"PreToolUse","tool_name":"`+tool+`","tool_input":{}}`)
		if code != 0 {
			t.Errorf("%s: exit %d, want 0 with a JSON deny", tool, code)
		}
		d := decisionOf(t, stdout)
		if d.PermissionDecision != "deny" || !strings.Contains(d.PermissionDecisionReason, "BLOCKED") {
			t.Errorf("%s: decision %+v, want deny explaining the block", tool, d)
		}
		if !strings.Contains(stderr, "BLOCKED") {
			t.Errorf("%s: stderr %q does not explain the block", tool, stderr)
		}
	}
}

func TestFailsClosedOnBadInput(t *testing.T) {
	for _, payload := range []string{"", "not json", `{"tool_name":`, `{}`, `{"tool_name":""}`} {
		_, stdout, _ := runWith(t, payload)
		if d := decisionOf(t, stdout); d.PermissionDecision != "deny" {
			t.Errorf("payload %q: decision %q, want deny", payload, d.PermissionDecision)
		}
	}
}

func TestAllowDefersSilently(t *testing.T) {
	code, stdout, stderr := runWith(t, `{"tool_name":"mcp__robinhood-trading__get_equity_quotes"}`)
	if code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("got exit=%d stdout=%q stderr=%q, want silent exit 0", code, stdout, stderr)
	}
}

func TestAskForAccountData(t *testing.T) {
	code, stdout, _ := runWith(t, `{"tool_name":"mcp__robinhood-trading__get_portfolio"}`)
	if code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	if d := decisionOf(t, stdout); d.PermissionDecision != "ask" {
		t.Fatalf("unexpected decision: %+v", d)
	}
}
