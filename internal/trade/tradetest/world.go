// Package tradetest is a fake Robinhood for tests of the trader and the bot:
// it serves only market-data tools and fails the test on anything else.
package tradetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

var (
	central, _ = time.LoadLocation("America/Chicago")
	eastern, _ = time.LoadLocation("America/New_York")
)

// Market is the fake. Closes are completed sessions; Live is today's last
// trade per symbol.
type Market struct {
	T      testing.TB
	Now    time.Time
	Closes map[string]map[string]float64
	Live   map[string]float64
	Spread float64           // fraction of price
	Stale  bool              // quotes 2 minutes old
	Report map[string]string // symbol -> upcoming report date
	Calls  []string
}

// Call serves get_equity_historicals, get_equity_quotes and
// get_earnings_calendar.
func (f *Market) Call(_ context.Context, tool string, args map[string]any) (json.RawMessage, error) {
	f.Calls = append(f.Calls, tool)
	switch tool {
	case "get_equity_historicals":
		return f.bars(args["symbols"].([]string))
	case "get_equity_quotes":
		return f.quotes(args["symbols"].([]string))
	case "get_earnings_calendar":
		var res []map[string]any
		for sym, d := range f.Report {
			res = append(res, map[string]any{"symbol": sym, "report": map[string]any{"date": d, "timing": "pm"}})
		}
		return json.Marshal(map[string]any{"data": map[string]any{"results": res}})
	}
	f.T.Fatalf("called %s: only market-data tools are allowed", tool)
	return nil, errors.New("unexpected tool")
}

func (f *Market) bars(syms []string) (json.RawMessage, error) {
	var res []map[string]any
	for _, sym := range syms {
		var bars []map[string]any
		for _, d := range sortedDates(f.Closes[sym]) {
			c := f.Closes[sym][d]
			bars = append(bars, map[string]any{
				"begins_at": d + "T00:00:00Z", "open_price": num(c), "high_price": num(c * 1.01),
				"low_price": num(c * 0.99), "close_price": num(c), "volume": 1000,
			})
		}
		res = append(res, map[string]any{"symbol": sym, "bars": bars})
	}
	return json.Marshal(map[string]any{"data": map[string]any{"results": res}})
}

func (f *Market) quotes(syms []string) (json.RawMessage, error) {
	var res []map[string]any
	qt := f.Now.Add(-5 * time.Second)
	if f.Stale {
		qt = f.Now.Add(-2 * time.Minute)
	}
	for _, sym := range syms {
		p, ok := f.Live[sym]
		if !ok {
			continue
		}
		dates := sortedDates(f.Closes[sym])
		prev := dates[len(dates)-1]
		half := p * f.Spread / 2
		res = append(res, map[string]any{"symbol": sym, "quote": map[string]any{
			"symbol": sym, "state": "active", "last_trade_price": num(p),
			"bid_price": num(p - half), "ask_price": num(p + half),
			"previous_close": num(f.Closes[sym][prev]), "previous_close_date": prev,
			"venue_bid_time": qt.UTC().Format(time.RFC3339Nano), "venue_ask_time": qt.UTC().Format(time.RFC3339Nano),
			"venue_last_trade_time": f.Now.Add(-time.Minute).UTC().Format(time.RFC3339Nano),
		}})
	}
	return json.Marshal(map[string]any{"data": map[string]any{"results": res}})
}

func num(x float64) string { return fmt.Sprintf("%.4f", x) }

func sortedDates(m map[string]float64) []string {
	var ds []string
	for d := range m {
		ds = append(ds, d)
	}
	sort.Strings(ds)
	return ds
}

// WeekdaysThrough returns n weekdays ending on end.
func WeekdaysThrough(end string, n int) []string {
	t, _ := time.Parse("2006-01-02", end)
	var out []string
	for len(out) < n {
		if t.Weekday() != time.Saturday && t.Weekday() != time.Sunday {
			out = append([]string{t.Format("2006-01-02")}, out...)
		}
		t = t.AddDate(0, 0, -1)
	}
	return out
}

// At returns a time on date at hh:mm Central.
func At(date string, hh, mm int) time.Time {
	d, _ := time.ParseInLocation("2006-01-02", date, central)
	return d.Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute)
}

// NewWorld writes dir/universe.json (AAA, BBB) and returns a market of 320
// sessions through Tuesday 2026-12-15: SPY and AAA trend up, then AAA falls
// 3% a day for three days (a dip signal on Wednesday); BBB drifts down.
// With down true, SPY instead falls below its 200-day average (the market
// filter is off).
func NewWorld(t testing.TB, dir string, down bool) (*Market, string) {
	u := filepath.Join(dir, "universe.json")
	if err := os.WriteFile(u, []byte(`{"index":"test","as_of":"2026-12-01","symbols":["AAA","BBB"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &Market{T: t, Closes: map[string]map[string]float64{"SPY": {}, "AAA": {}, "BBB": {}}, Spread: 0.0004}
	dates := WeekdaysThrough("2026-12-15", 320)
	for i, d := range dates {
		f.Closes["SPY"][d] = 400 * math.Exp(0.001*float64(i))
		if down && i > 280 {
			f.Closes["SPY"][d] = 400 * math.Exp(0.001*280) * math.Pow(0.99, float64(i-280))
		}
		a := 100 * math.Exp(0.0015*float64(i))
		if back := len(dates) - 1 - i; back < 3 {
			a = 100 * math.Exp(0.0015*float64(len(dates)-4)) * math.Pow(0.97, float64(3-back))
		}
		f.Closes["AAA"][d] = a
		f.Closes["BBB"][d] = 60 - 10*float64(i)/float64(len(dates))
	}
	last := dates[len(dates)-1]
	f.Live = map[string]float64{"SPY": f.Closes["SPY"][last] * 1.001, "AAA": f.Closes["AAA"][last] * 0.995, "BBB": 50}
	return f, u
}

// NextDay records today's live prices as completed closes, applies live,
// and moves the clock to 9:20am Central on date.
func (f *Market) NextDay(date string, live map[string]float64) {
	today := f.Now.In(eastern).Format("2006-01-02")
	for sym, p := range f.Live {
		f.Closes[sym][today] = p
	}
	for sym, p := range live {
		f.Live[sym] = p
	}
	f.Now = At(date, 9, 20)
}
