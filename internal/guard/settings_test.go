package guard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type claudeSettings struct {
	Permissions struct {
		Allow []string `json:"allow"`
		Deny  []string `json:"deny"`
	} `json:"permissions"`
	Hooks map[string][]struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	} `json:"hooks"`
}

func loadSettings(t *testing.T) claudeSettings {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", ".claude", "settings.json"))
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	var s claudeSettings
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("parse settings: %v", err)
	}
	return s
}

func robinhoodRules(rules []string) []string {
	var out []string
	for _, r := range rules {
		if strings.HasPrefix(r, ServerPrefix) {
			out = append(out, strings.TrimPrefix(r, ServerPrefix))
		}
	}
	sort.Strings(out)
	return out
}

// The Claude Code allow list must be exactly the guard's Allow tier: no
// account-data or mutating tool may be pre-approved in settings.
func TestSettingsAllowMatchesGuard(t *testing.T) {
	got := robinhoodRules(loadSettings(t).Permissions.Allow)
	want := AllowedTools()
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("settings allow list drifted from guard.marketData\nsettings: %v\nguard:    %v", got, want)
	}
}

func TestSettingsDenyCoversKnownDenied(t *testing.T) {
	deny := map[string]bool{}
	for _, n := range robinhoodRules(loadSettings(t).Permissions.Deny) {
		deny[n] = true
	}
	for _, n := range KnownDenied {
		if !deny[n] {
			t.Errorf("settings.json deny list is missing %q", n)
		}
	}
}

func TestSettingsHookIsWired(t *testing.T) {
	for _, h := range loadSettings(t).Hooks["PreToolUse"] {
		if h.Matcher != "mcp__robinhood-trading__.*" {
			continue
		}
		for _, c := range h.Hooks {
			if strings.Contains(c.Command, "./cmd/rh-guard") && strings.HasSuffix(c.Command, "|| exit 2") {
				return
			}
		}
	}
	t.Fatal("PreToolUse hook running ./cmd/rh-guard (fail-closed with `|| exit 2`) not found for robinhood tools")
}
