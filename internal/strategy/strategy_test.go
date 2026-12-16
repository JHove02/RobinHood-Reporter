package strategy

import (
	"math"
	"testing"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/market"
)

// sessions returns n weekday dates starting 2020-01-01.
func sessions(n int) []string {
	var out []string
	d := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for len(out) < n {
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			out = append(out, d.Format("2006-01-02"))
		}
		d = d.AddDate(0, 0, 1)
	}
	return out
}

// mkBars builds bars from closes with a +-1% high/low and open = previous close.
func mkBars(dates []string, closes []float64) []market.Bar {
	out := make([]market.Bar, len(closes))
	for i, c := range closes {
		o := c
		if i > 0 {
			o = closes[i-1]
		}
		out[i] = market.Bar{Date: dates[i], Open: o, High: math.Max(o, c) * 1.01, Low: math.Min(o, c) * 0.99, Close: c, Volume: 1e6}
	}
	return out
}

func rising(n int, start, step float64) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = start + step*float64(i)
	}
	return out
}

// bullView has SPY rising (market filter on) plus the given symbols.
func bullView(n int, syms map[string][]float64) *View {
	d := sessions(n)
	bars := map[string][]market.Bar{Benchmark: mkBars(d, rising(n, 100, 0.1))}
	for s, c := range syms {
		bars[s] = mkBars(d, c)
	}
	return NewView(bars, nil)
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestRSI(t *testing.T) {
	r := rsi([]float64{1, 2, 1, 2, 1}, 2)
	if !math.IsNaN(r[1]) || !near(r[2], 50) || !near(r[3], 75) {
		t.Fatalf("rsi = %v, want NaN at 1, 50 at 2, 75 at 3", r)
	}
	if r := rsi(rising(10, 1, 1), 3); !near(r[9], 100) {
		t.Fatalf("rising rsi = %v, want 100", r[9])
	}
	if r := rsi(rising(10, 20, -1), 3); !near(r[9], 0) {
		t.Fatalf("falling rsi = %v, want 0", r[9])
	}
}

func TestSMAAndExtremes(t *testing.T) {
	c := []float64{1, 2, 3, 4, 5}
	if s := sma(c, 3); !math.IsNaN(s[1]) || !near(s[2], 2) || !near(s[4], 4) {
		t.Fatalf("sma = %v", s)
	}
	hi := prevExtreme(c, 2, true)
	if !math.IsNaN(hi[1]) || !near(hi[2], 2) || !near(hi[4], 4) {
		t.Fatalf("prev high excludes the current bar: got %v", hi)
	}
	lo := prevExtreme([]float64{5, 3, 4, 1}, 2, false)
	if !near(lo[3], 3) {
		t.Fatalf("prev low = %v, want 3 at index 3", lo)
	}
}

func TestATRConstantRange(t *testing.T) {
	n := 20
	h, l, c := make([]float64, n), make([]float64, n), make([]float64, n)
	for i := range c {
		c[i], h[i], l[i] = 10, 11, 9
	}
	if a := atr(h, l, c, 5); !near(a[n-1], 2) || !math.IsNaN(a[4]) {
		t.Fatalf("atr = %v", a)
	}
}

func TestIndicatorsSkipGaps(t *testing.T) {
	v := bullView(10, map[string][]float64{"AAA": rising(10, 1, 1)})
	s := v.S("AAA")
	s.Bars[5] = market.Bar{} // a halt
	sma := s.SMA(2)
	if !math.IsNaN(sma[5]) || !near(sma[6], (5+7)/2.0) {
		t.Fatalf("sma over a gap = %v, want NaN at 5 and 6 at 6", sma)
	}
}

func TestMarketFilter(t *testing.T) {
	v := bullView(260, nil)
	if MarketOK(v, 150) {
		t.Fatal("market filter on before 200 sessions of history")
	}
	if !MarketOK(v, 250) {
		t.Fatal("market filter off in a rising market")
	}
	falling := NewView(map[string][]market.Bar{Benchmark: mkBars(sessions(260), rising(260, 200, -0.2))}, nil)
	if MarketOK(falling, 250) || Scan(Dip{}, falling, 250) != nil {
		t.Fatal("no buys allowed below the 200-day average")
	}
}

func TestDipEntryAndExit(t *testing.T) {
	n := 260
	c := rising(n, 100, 0.2)
	// Three sharp down days ending at 250, still far above the 200-day average.
	c[248], c[249], c[250] = c[247]-3, c[247]-6, c[247]-9
	c[251] = c[247] - 8 // still below its 5-day average
	c[252] = c[247] + 2 // bounces above it
	v := bullView(n, map[string][]float64{"AAA": c})
	sig := Scan(Dip{}, v, 250)
	if len(sig) != 1 || sig[0].Symbol != "AAA" || sig[0].MaxDays != 10 || sig[0].Stop >= c[250] {
		t.Fatalf("dip signal = %+v", sig)
	}
	if got := Scan(Dip{}, v, 240); len(got) != 0 {
		t.Fatalf("no dip on a quiet day, got %+v", got)
	}
	p := Position{Signal: sig[0], EntryDay: 250, EntryPrice: c[250]}
	if _, ok := CheckExit(Dip{}, v, p, 250); ok {
		t.Fatal("sold on the day it was bought")
	}
	if _, ok := CheckExit(Dip{}, v, p, 251); ok {
		t.Fatal("sold before the bounce")
	}
	if e, ok := CheckExit(Dip{}, v, p, 252); !ok || e.Reason != "signal" {
		t.Fatalf("want a signal exit on the bounce, got %+v %v", e, ok)
	}
}

func TestStopGapFillsAtOpen(t *testing.T) {
	n := 30
	v := bullView(n, map[string][]float64{"AAA": rising(n, 100, 0)})
	s := v.S("AAA")
	s.Bars[21] = market.Bar{Date: v.Dates[21], Open: 90, High: 92, Low: 89, Close: 91}
	p := Position{Signal: Signal{Symbol: "AAA", Stop: 95}, EntryDay: 20, EntryPrice: 100}
	e, ok := CheckExit(Dip{}, v, p, 21)
	if !ok || e.Reason != "stop" || e.Price != 90 {
		t.Fatalf("gap below the stop should fill at the open (90), got %+v", e)
	}
	s.Bars[21] = market.Bar{Date: v.Dates[21], Open: 99, High: 100, Low: 94, Close: 98}
	if e, _ := CheckExit(Dip{}, v, p, 21); e.Price != 95 {
		t.Fatalf("intraday stop should fill at the stop (95), got %+v", e)
	}
}

func TestTimeLimit(t *testing.T) {
	n := 30
	v := bullView(n, map[string][]float64{"AAA": rising(n, 100, 0)})
	p := Position{Signal: Signal{Symbol: "AAA", MaxDays: 3}, EntryDay: 10, EntryPrice: 100}
	if _, ok := CheckExit(PEAD{}, v, p, 12); ok {
		t.Fatal("time exit too early")
	}
	if e, ok := CheckExit(PEAD{}, v, p, 13); !ok || e.Reason != "time" {
		t.Fatalf("want time exit after 3 sessions, got %+v", e)
	}
}

func TestBreakout(t *testing.T) {
	n := 260
	c := rising(n, 100, 0)
	for i := 200; i < 250; i++ {
		c[i] = 100 + float64(i%3) // a range
	}
	c[250] = 110 // new 55-day high
	c[251], c[252] = 108, 90
	v := bullView(n, map[string][]float64{"AAA": c})
	sig := Scan(Breakout{}, v, 250)
	if len(sig) != 1 || sig[0].Stop >= 110 || sig[0].MaxDays != 0 {
		t.Fatalf("breakout signal = %+v", sig)
	}
	p := Position{Signal: sig[0], EntryDay: 250, EntryPrice: 110}
	if _, ok := CheckExit(Breakout{}, v, p, 251); ok {
		t.Fatal("exited inside the channel")
	}
	if e, ok := CheckExit(Breakout{}, v, p, 252); !ok {
		t.Fatalf("want an exit below the 20-day low, got %+v", e)
	}
}

func TestMomentumWeeklyRanking(t *testing.T) {
	n := 300
	syms := map[string][]float64{
		"AAA": rising(n, 10, 0.5),
		"BBB": rising(n, 10, 0.3),
		"CCC": rising(n, 10, 0.1),
		"DDD": rising(n, 100, -0.1),
	}
	v := bullView(n, syms)
	t0 := 0
	for t0 = 260; !WeeklyCheck(v, t0); t0++ {
	}
	if got := Scan(Momentum{}, v, t0+1); got != nil && len(got) > 0 {
		t.Fatal("momentum trades only at the weekly check")
	}
	sig := Scan(Momentum{}, v, t0)
	if len(sig) != 3 || sig[0].Symbol != "AAA" || !sig[0].Primary || !sig[1].Primary || sig[2].Primary {
		t.Fatalf("want AAA, BBB primary then CCC (DDD negative), got %+v", sig)
	}
}

func TestPEADGapDay(t *testing.T) {
	d := sessions(30)
	v := NewView(map[string][]market.Bar{Benchmark: mkBars(d, rising(30, 100, 0))}, nil)
	if g := GapDay(v, d[10], "am"); g != 10 {
		t.Fatalf("am report reacts the same day, got %d", g)
	}
	if g := GapDay(v, d[10], "pm"); g != 11 {
		t.Fatalf("pm report reacts the next session, got %d", g)
	}
	if g := GapDay(v, "2020-01-04", "am"); v.Dates[g] != "2020-01-06" { // a Saturday
		t.Fatalf("weekend report reacts next session, got %s", v.Dates[g])
	}
	if g := GapDay(v, d[10], ""); g != -1 {
		t.Fatal("unknown timing must not trade")
	}
}

func TestPEADEntry(t *testing.T) {
	n := 260
	d := sessions(n)
	c := rising(n, 100, 0)
	bars := mkBars(d, c)
	bars[250] = market.Bar{Date: d[250], Open: 103, High: 106, Low: 102.5, Close: 105} // +3% gap that held
	bars[251] = market.Bar{Date: d[251], Open: 105, High: 105, Low: 101, Close: 102}   // closes below gap-day low
	all := map[string][]market.Bar{Benchmark: mkBars(d, rising(n, 100, 0.1)), "AAA": bars, "BBB": bars}
	earn := map[string][]market.Earnings{
		"AAA": {{Date: d[249], Timing: "pm", Estimate: 1, Actual: 1.2, HasActual: true, HasEst: true}},
		"BBB": {{Date: d[249], Timing: "pm", Estimate: 1, Actual: 0.9, HasActual: true, HasEst: true}}, // a miss
	}
	v := NewView(all, earn)
	sig := Scan(PEAD{}, v, 250)
	if len(sig) != 1 || sig[0].Symbol != "AAA" || sig[0].Ref != 102.5 || sig[0].MaxDays != 20 {
		t.Fatalf("pead signal = %+v", sig)
	}
	p := Position{Signal: sig[0], EntryDay: 250, EntryPrice: 105}
	if e, ok := CheckExit(PEAD{}, v, p, 251); !ok || e.Reason != "signal" {
		t.Fatalf("want exit on a close below the gap-day low, got %+v", e)
	}
	if got := (PEAD{}).DataStart(v); got != d[249] {
		t.Fatalf("data start = %s", got)
	}
}
