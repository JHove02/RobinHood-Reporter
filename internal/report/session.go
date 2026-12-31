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

// nextSession is the next Monday–Friday after d that isn't an NYSE holiday.
// Unscheduled closures (such as national days of mourning) are not known here.
func nextSession(d string) string {
	t, err := time.Parse(dateLayout, d)
	if err != nil {
		return ""
	}
	for {
		t = t.AddDate(0, 0, 1)
		if wd := t.Weekday(); wd != time.Saturday && wd != time.Sunday && !marketHoliday(t) {
			return t.Format(dateLayout)
		}
	}
}

// marketHoliday reports whether weekday t is a scheduled NYSE full-day closure.
func marketHoliday(t time.Time) bool {
	y, m, d := t.Date()
	monday := t.Weekday() == time.Monday
	switch {
	case m == time.January && monday && d >= 15 && d <= 21: // Martin Luther King Jr. Day
		return true
	case m == time.February && monday && d >= 15 && d <= 21: // Presidents' Day
		return true
	case m == time.May && monday && d >= 25: // Memorial Day
		return true
	case m == time.September && monday && d <= 7: // Labor Day
		return true
	case m == time.November && t.Weekday() == time.Thursday && d >= 22 && d <= 28: // Thanksgiving
		return true
	}
	if t.Format(dateLayout) == easter(y).AddDate(0, 0, -2).Format(dateLayout) { // Good Friday
		return true
	}
	if fixedHoliday(t) {
		return true
	}
	// A fixed-date holiday on Sunday is observed on Monday, and one on Saturday
	// on Friday, except New Year's Day: NYSE stays open on Friday, December 31.
	if monday {
		return fixedHoliday(t.AddDate(0, 0, -1))
	}
	return t.Weekday() == time.Friday && d != 31 && fixedHoliday(t.AddDate(0, 0, 1))
}

// fixedHoliday reports New Year's Day, Juneteenth, July 4 and Christmas.
func fixedHoliday(t time.Time) bool {
	switch _, m, d := t.Date(); m {
	case time.January:
		return d == 1
	case time.June:
		return d == 19
	case time.July:
		return d == 4
	case time.December:
		return d == 25
	}
	return false
}

// easter is Easter Sunday of year y (the anonymous Gregorian algorithm).
func easter(y int) time.Time {
	a, b, c := y%19, y/100, y%100
	h := (19*a + b - b/4 - (b-(b+8)/25+1)/3 + 15) % 30
	l := (32 + 2*(b%4) + 2*(c/4) - h - c%4) % 7
	n := h + l - 7*((a+11*h+22*l)/451) + 114
	return time.Date(y, time.Month(n/31), n%31+1, 0, 0, 0, 0, time.UTC)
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
