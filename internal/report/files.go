package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// HistoryDir holds one data.json copy per session, kept permanently.
const HistoryDir = "history"

// ReportPath is the Markdown report for date under dir.
func ReportPath(dir, date string) string { return filepath.Join(dir, date+".md") }

// Finished reports whether the report for date exists with no placeholders.
func Finished(dir, date string) bool {
	b, err := os.ReadFile(ReportPath(dir, date))
	return err == nil && !strings.Contains(string(b), WriteMarker)
}

// ErrAlreadyFinished means a completed report would be overwritten.
var ErrAlreadyFinished = errors.New("report: a finished report already exists for that date (use -force to overwrite)")

// Write saves raw responses, computed data, and the skeleton report:
//
//	dir/DATE/raw/<name>.json
//	dir/DATE/data.json
//	dir/DATE.md
func Write(dir string, d *Data, raw map[string]json.RawMessage, force bool) (string, error) {
	if !force && Finished(dir, d.Date) {
		return "", ErrAlreadyFinished
	}
	rawDir := filepath.Join(dir, d.Date, "raw")
	if err := os.MkdirAll(rawDir, 0o755); err != nil {
		return "", err
	}
	for name, r := range raw {
		if err := os.WriteFile(filepath.Join(rawDir, name+".json"), r, 0o644); err != nil {
			return "", err
		}
	}
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, d.Date, "data.json"), data, 0o644); err != nil {
		return "", err
	}
	// Permanent compact copy for dashboard trend charts; cleanup never
	// deletes history/.
	if err := os.MkdirAll(filepath.Join(dir, HistoryDir), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, HistoryDir, d.Date+".json"), data, 0o644); err != nil {
		return "", err
	}
	path := ReportPath(dir, d.Date)
	if err := os.WriteFile(path, []byte(Render(d)), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// LoadWatchlist reads the private followed-tickers config. A missing file
// means no followed tickers.
func LoadWatchlist(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var w Watchlist
	if err := json.Unmarshal(b, &w); err != nil {
		return nil, fmt.Errorf("report: parse %s: %w", path, err)
	}
	var out []string
	for _, s := range w.Symbols {
		if s = strings.ToUpper(strings.TrimSpace(s)); s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}
