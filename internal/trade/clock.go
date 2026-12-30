package trade

import (
	"fmt"
	"time"
	_ "time/tzdata" // Windows has no system time zone database
)

// Central is the schedule's time zone; Eastern is the exchange's.
var (
	Central = mustLoad("America/Chicago")
	Eastern = mustLoad("America/New_York")
)

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

const dateLayout = "2006-01-02"

// Session is one trading day's regular hours.
type Session struct {
	Date  string
	Open  time.Time
	Close time.Time
	Early bool // closes at 1:00pm ET
}

// SessionFor returns the regular-hours session for the Eastern date of now:
// 9:30am to 4:00pm ET, or to 1:00pm ET on NYSE early-close days. Whether the
// market is open at all that day is decided from data (see Trader.marketOpen).
func SessionFor(now time.Time) Session {
	et := now.In(Eastern)
	y, m, d := et.Date()
	s := Session{
		Date:  et.Format(dateLayout),
		Open:  time.Date(y, m, d, 9, 30, 0, 0, Eastern),
		Close: time.Date(y, m, d, 16, 0, 0, 0, Eastern),
	}
	if EarlyClose(et) {
		s.Early = true
		s.Close = time.Date(y, m, d, 13, 0, 0, 0, Eastern)
	}
	return s
}

// EarlyClose reports NYSE's regular 1:00pm ET early closes: the day after
// Thanksgiving, Christmas Eve, and July 3 when each falls Monday-Friday
// (Christmas Eve and July 3 only Monday-Thursday: on a Friday the holiday is
// observed that day and the market is closed).
func EarlyClose(t time.Time) bool {
	y, m, d := t.Date()
	wd := t.Weekday()
	switch {
	case m == time.November:
		return d == thanksgiving(y)+1
	case m == time.December && d == 24:
		return wd >= time.Monday && wd <= time.Thursday
	case m == time.July && d == 3:
		return wd >= time.Monday && wd <= time.Thursday
	}
	return false
}

// thanksgiving is the day of the month of the fourth Thursday of November.
func thanksgiving(y int) int {
	first := time.Date(y, time.November, 1, 0, 0, 0, 0, time.UTC).Weekday()
	off := (int(time.Thursday) - int(first) + 7) % 7
	return 1 + off + 21
}

// BuyRun is the only run that buys, and the only one where close-based exits
// (exit signals, time limits) fire: the run nearest the close, where the
// current price best stands in for the close the backtest acted on. Earlier
// runs and trader watch apply stops only.
const BuyRun = 3

// ScheduledRun returns run n's start time on now's Central date.
func ScheduledRun(now time.Time, n int) (time.Time, error) {
	if n < 1 || n > len(RunTimes) {
		return time.Time{}, fmt.Errorf("trade: run must be 1-%d", len(RunTimes))
	}
	hm, err := time.Parse("15:04", RunTimes[n-1])
	if err != nil {
		return time.Time{}, err
	}
	c := now.In(Central)
	y, m, d := c.Date()
	return time.Date(y, m, d, hm.Hour(), hm.Minute(), 0, 0, Central), nil
}

// CheckWindow says whether run n may act at now: within RunWindow of its
// scheduled time, and inside the session minus MarketBuffer at both ends.
func CheckWindow(now time.Time, n int, s Session) error {
	at, err := ScheduledRun(now, n)
	if err != nil {
		return err
	}
	if now.Before(at) {
		return fmt.Errorf("run %d is scheduled for %s; it is too early", n, at.Format("3:04pm MST"))
	}
	if now.Sub(at) > RunWindow {
		return fmt.Errorf("run %d was scheduled for %s; more than %v late, so it is missed", n, at.Format("3:04pm MST"), RunWindow)
	}
	return InSession(now, s)
}

// InSession says whether orders are allowed at now: after the open plus
// MarketBuffer and before the close minus MarketBuffer.
func InSession(now time.Time, s Session) error {
	if now.Before(s.Open.Add(MarketBuffer)) {
		return fmt.Errorf("too close to the open (orders start %s)", s.Open.Add(MarketBuffer).In(Central).Format("3:04pm MST"))
	}
	if !now.Before(s.Close.Add(-MarketBuffer)) {
		early := ""
		if s.Early {
			early = " (early close day)"
		}
		return fmt.Errorf("too close to the close%s (orders stop %s)", early, s.Close.Add(-MarketBuffer).In(Central).Format("3:04pm MST"))
	}
	return nil
}

// AddSessions returns the date n weekdays after date (holidays not counted).
func AddSessions(date string, n int) string {
	t, err := time.Parse(dateLayout, date)
	if err != nil {
		return date
	}
	for n > 0 {
		t = t.AddDate(0, 0, 1)
		if t.Weekday() != time.Saturday && t.Weekday() != time.Sunday {
			n--
		}
	}
	return t.Format(dateLayout)
}
