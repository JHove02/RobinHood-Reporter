package report

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCleanup(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"2026-11-27.md", "2026-11-30.md", "2026-12-07.md", "concepts.json", "notes.md"} {
		os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644)
	}
	os.MkdirAll(filepath.Join(dir, "2026-11-27", "raw"), 0o755)
	today := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) // Wednesday; cutoff Monday 2026-11-30
	if got := RetentionCutoff(today); got != "2026-11-30" {
		t.Fatalf("cutoff = %s", got)
	}
	dry, _ := Cleanup(dir, today, true)
	if strings.Join(dry, ",") != "2026-11-27,2026-11-27.md" {
		t.Fatalf("dry run = %v", dry)
	}
	if _, err := os.Stat(filepath.Join(dir, "2026-11-27.md")); err != nil {
		t.Fatal("dry run deleted a file")
	}
	Cleanup(dir, today, false)
	left, _ := os.ReadDir(dir)
	var names []string
	for _, e := range left {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "2026-11-30.md,2026-12-07.md,concepts.json,notes.md" {
		t.Fatalf("left = %v", names)
	}
}

// The word count matches the old check-report.ps1 regex, which also counts
// stray punctuation like "." and "--": 9 here.
func TestCheckReport(t *testing.T) {
	dir := t.TempDir()
	md := "# Title\n\nOne two three [link](https://x.y/z).\n\n| a | b |\n\n" + WriteMarker + " x -->\n\n## Trades (paper)\nmany more words here\n"
	os.WriteFile(ReportPath(dir, "2026-12-09"), []byte(md), 0o644)
	c, err := CheckReport(dir, "2026-12-09")
	if err != nil {
		t.Fatal(err)
	}
	if c.Placeholders != 1 || c.OK() || c.Words != 9 {
		t.Fatalf("check = %+v", c)
	}
}
