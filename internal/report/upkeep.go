package report

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// RetentionCutoff is the oldest report date kept on today: the Monday of last
// week (the current and previous week are kept; weeks start Monday).
func RetentionCutoff(today time.Time) string {
	sinceMonday := (int(today.Weekday()) + 6) % 7
	return today.AddDate(0, 0, -sinceMonday-7).Format(dateLayout)
}

var datedName = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})(\.md)?$`)

// Cleanup deletes dated reports (dir/DATE.md and dir/DATE/) older than the
// retention cutoff. Everything else, including concepts.json, is kept. With
// dry true it only lists them. It returns the names removed (or to remove).
func Cleanup(dir string, today time.Time, dry bool) ([]string, error) {
	cutoff := RetentionCutoff(today)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		m := datedName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		if _, err := time.Parse(dateLayout, m[1]); err != nil || m[1] >= cutoff {
			continue
		}
		if !dry {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				return out, err
			}
		}
		out = append(out, e.Name())
	}
	return out, nil
}

// Check is a finished report's readiness: placeholders left and prose words.
type Check struct {
	Placeholders int
	Words        int
}

// OK means no placeholders are left. Words outside 800-1200 only warn.
func (c Check) OK() bool { return c.Placeholders == 0 }

func (c Check) String() string {
	s := fmt.Sprintf("placeholders left: %d\nprose words: %d (target 800-1200)", c.Placeholders, c.Words)
	if c.Placeholders > 0 {
		s += "\nFAIL: fill every placeholder"
	}
	if c.Words < 800 || c.Words > 1200 {
		s += "\nWARN: prose length outside target"
	}
	return s
}

var (
	linkURL  = regexp.MustCompile(`\(https?://[^)]*\)`)
	wordRe   = regexp.MustCompile(`[A-Za-z0-9'%.$+\-]+`)
	skipLine = regexp.MustCompile(`^\s*(\||#|_52)`)
)

// CheckReport reads dir/DATE.md. Prose is everything before "## What I
// changed" (and before "## Trades (paper)"), minus tables, headings and link
// URLs.
func CheckReport(dir, date string) (Check, error) {
	b, err := os.ReadFile(ReportPath(dir, date))
	if err != nil {
		return Check{}, err
	}
	text := string(b)
	c := Check{Placeholders: strings.Count(text, WriteMarker)}
	body := strings.SplitN(text, "## What I changed", 2)[0]
	body = strings.SplitN(body, "## Trades (paper)", 2)[0]
	var keep []string
	for _, line := range strings.Split(body, "\n") {
		if !skipLine.MatchString(line) {
			keep = append(keep, line)
		}
	}
	prose := linkURL.ReplaceAllString(strings.Join(keep, " "), "")
	c.Words = len(wordRe.FindAllString(prose, -1))
	return c, nil
}
