package report

import (
	"sort"
	"time"
	_ "time/tzdata" // embed zone data; Windows has no system tz database
)

// Eastern is the exchange time zone.
var Eastern = mustLoad("America/New_York")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

const dateLayout = "2006-01-02"

// etDate converts an RFC3339 timestamp to its US/Eastern calendar date.
func etDate(ts string) (string, bool) {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return "", false
	}
	return t.In(Eastern).Format(dateLayout), true
}

// sessionDates returns the sorted dates of real (non-interpolated) bars.
func sessionDates(bars []bar) []string {
	var out []string
	for _, b := range bars {
		if !b.Interpolated && b.close().OK {
			out = append(out, b.date())
		}
	}
	sort.Strings(out)
	return out
}

// closeOn returns the close of the real bar dated d.
func closeOn(bars []bar, d string) (float64, bool) {
	for _, b := range bars {
		if !b.Interpolated && b.date() == d && b.close().OK {
			return b.close().V, true
		}
	}
	return 0, false
}

// closeBefore returns the close of the latest real bar dated before d: the
// previous session's close.
func closeBefore(bars []bar, d string) (float64, bool) {
	best, val, ok := "", 0.0, false
	for _, b := range bars {
		bd := b.date()
		if b.Interpolated || !b.close().OK || bd >= d {
			continue
		}
		if bd > best {
			best, val, ok = bd, b.close().V, true
		}
	}
	return val, ok
}

// nextWeekday is the next Monday–Friday after d. Market holidays are not
// known here; the writer is told to treat the date as the next likely session.
func nextWeekday(d string) string {
	t, err := time.Parse(dateLayout, d)
	if err != nil {
		return ""
	}
	for {
		t = t.AddDate(0, 0, 1)
		if wd := t.Weekday(); wd != time.Saturday && wd != time.Sunday {
			return t.Format(dateLayout)
		}
	}
}

func addDays(d string, n int) string {
	t, _ := time.Parse(dateLayout, d)
	return t.AddDate(0, 0, n).Format(dateLayout)
}

// Missing returns the sessions that still need a report, oldest first:
// sessions after the newest finished one, capped to the most recent max.
// With no finished report at all, only the latest session is returned, so a
// first start does not backfill history. sessions must be sorted ascending.
func Missing(sessions []string, finished func(date string) bool, max int) []string {
	lastDone := ""
	for _, d := range sessions {
		if finished(d) {
			lastDone = d
		}
	}
	var out []string
	if lastDone == "" {
		if len(sessions) > 0 {
			out = sessions[len(sessions)-1:]
		}
		return out
	}
	for _, d := range sessions {
		if d > lastDone {
			out = append(out, d)
		}
	}
	if len(out) > max {
		out = out[len(out)-max:]
	}
	return out
}
