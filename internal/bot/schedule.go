// Package bot is the orchestrator: one long-running process that runs every
// scheduled job. Jobs that need judgment (choosing trades, writing the
// report) run Claude Code headless; everything mechanical runs in-process.
package bot

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/trade"
)

// Job kinds.
const (
	KindTrade  = "trade"
	KindWatch  = "watch"
	KindReport = "report"
)

// Times (Central) for the jobs that aren't trade runs.
const (
	watchFirst = "08:45" // first stop check: the open (8:30) plus the 15-minute buffer
	watchLast  = "14:30" // last stop check before the closing buffer (2:45)
	watchEvery = 15 * time.Minute
	reportAt   = "15:35" // 35 minutes after the close
)

// Slot is one scheduled job on one day. It may start from At until Until.
type Slot struct {
	Key   string
	Kind  string
	Run   int // trade run number
	At    time.Time
	Until time.Time
}

func clock(day time.Time, hm string) time.Time {
	t, err := time.Parse("15:04", hm)
	if err != nil {
		panic(err)
	}
	y, m, d := day.In(trade.Central).Date()
	return time.Date(y, m, d, t.Hour(), t.Minute(), 0, 0, trade.Central)
}

// Slots is day's schedule, in the order jobs should run when several are
// due at once: trade runs, then stop checks, then the report. Weekends have
// none; holidays are found by the jobs themselves (the market isn't open).
func Slots(day time.Time) []Slot {
	c := day.In(trade.Central)
	if c.Weekday() == time.Saturday || c.Weekday() == time.Sunday {
		return nil
	}
	date := c.Format("2006-01-02")
	var out []Slot
	for i, hm := range trade.RunTimes {
		at := clock(c, hm)
		out = append(out, Slot{Key: fmt.Sprintf("%s trade-%d", date, i+1), Kind: KindTrade, Run: i + 1, At: at, Until: at.Add(trade.RunWindow)})
	}
	for at := clock(c, watchFirst); !at.After(clock(c, watchLast)); at = at.Add(watchEvery) {
		out = append(out, Slot{Key: date + " watch " + at.Format("15:04"), Kind: KindWatch, At: at, Until: at.Add(watchEvery)})
	}
	rep := clock(c, reportAt)
	end := time.Date(c.Year(), c.Month(), c.Day(), 23, 59, 59, 0, trade.Central)
	out = append(out, Slot{Key: date + " report", Kind: KindReport, At: rep, Until: end})
	return out
}

// Due returns the slots that may start at now and haven't run. A slot whose
// window has passed is simply missed: trade runs and stop checks are never
// caught up. (Missed reports are caught up by the report job itself.)
func Due(now time.Time, done map[string]bool) []Slot {
	var out []Slot
	for _, s := range Slots(now) {
		if !done[s.Key] && !now.Before(s.At) && now.Before(s.Until) {
			out = append(out, s)
		}
	}
	return out
}

// Next returns the next slots that start after now, up to n.
func Next(now time.Time, n int) []Slot {
	var out []Slot
	for d := 0; d < 8 && len(out) < n; d++ {
		for _, s := range Slots(now.AddDate(0, 0, d)) {
			if s.At.After(now) {
				out = append(out, s)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// state is trading/bot-state.json: which of today's slots have run, so a
// restart doesn't repeat a trade run.
type state struct {
	Date string          `json:"date"`
	Done map[string]bool `json:"done"`
}

func loadState(path, date string) state {
	var s state
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	if s.Date != date || s.Done == nil {
		s = state{Date: date, Done: map[string]bool{}}
	}
	return s
}

func (s state) save(path string) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}
