// Command rh-guard is a Claude Code PreToolUse hook that enforces the
// read-only policy in internal/guard for Robinhood MCP tools.
//
// It reads the hook payload as JSON on stdin and:
//   - deny  -> prints a JSON "deny" decision on stdout (and the reason on
//     stderr) and exits 0.
//   - ask   -> prints a JSON "ask" decision so a human must approve the call.
//   - allow -> prints nothing and exits 0, deferring to the normal permission
//     rules. The hook never grants permission; it can only tighten it.
//
// Any malformed or unexpected input is treated as deny (fail closed).
//
// Decisions go through stdout JSON rather than exit code 2 because the hook
// runs via `go run`, which rewrites any non-zero program exit to 1, and Claude
// Code treats exit 1 as a non-blocking error. The hook command in
// .claude/settings.json appends `|| exit 2` so a build failure or crash still
// blocks the call.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/JHove02/robinhood-reporter/internal/guard"
)

type hookInput struct {
	ToolName string `json:"tool_name"`
}

type hookSpecificOutput struct {
	HookEventName            string `json:"hookEventName"`
	PermissionDecision       string `json:"permissionDecision"`
	PermissionDecisionReason string `json:"permissionDecisionReason"`
}

type hookOutput struct {
	HookSpecificOutput hookSpecificOutput `json:"hookSpecificOutput"`
}

// failExitCode is used only when the decision itself cannot be written.
const failExitCode = 2

func main() {
	os.Exit(run(os.Stdin, os.Stdout, os.Stderr))
}

func run(stdin io.Reader, stdout, stderr io.Writer) int {
	raw, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
	if err != nil {
		return emit(stdout, stderr, "deny", fmt.Sprintf("rh-guard: could not read hook input: %v", err))
	}
	var in hookInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return emit(stdout, stderr, "deny", fmt.Sprintf("rh-guard: hook input is not valid JSON: %v", err))
	}

	switch guard.Decide(in.ToolName) {
	case guard.Allow:
		return 0
	case guard.Ask:
		return emit(stdout, nil, "ask", fmt.Sprintf(
			"%s reads your private Robinhood account data. Approve only if this report needs it.", in.ToolName))
	default:
		return emit(stdout, stderr, "deny", fmt.Sprintf(
			"rh-guard: BLOCKED %q. This project is a read-only reporter: it must never trade, "+
				"change account state, or call Robinhood tools that are not on the read-only "+
				"allowlist in internal/guard/guard.go. Do not retry or look for a workaround.",
			in.ToolName))
	}
}

// emit writes a PreToolUse permission decision. If stderr is non-nil the
// reason is also written there for logs.
func emit(stdout, stderr io.Writer, decision, reason string) int {
	if stderr != nil {
		fmt.Fprintln(stderr, reason)
	}
	out := hookOutput{hookSpecificOutput{
		HookEventName:            "PreToolUse",
		PermissionDecision:       decision,
		PermissionDecisionReason: reason,
	}}
	if err := json.NewEncoder(stdout).Encode(out); err != nil {
		fmt.Fprintf(os.Stderr, "rh-guard: could not write decision: %v\n", err)
		return failExitCode
	}
	return 0
}
