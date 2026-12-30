package backtest

import (
	"math"
	"testing"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/market"
	"github.com/JHove02/robinhood-reporter/internal/strategy"
)

func TestSummarize(t *testing.T) {
	s := Summarize([]Trade{
		{Return: 0.10, Reason: "signal", Sessions: 3},
		{Return: -0.05, Reason: "stop", Sessions: 1},
		{Return: 0.01, Reason: "time", Sessions: 10},
		{Return: -0.02, Reason: "stop", Sessions: 2},
	})
	if s.Trades != 4 || s.WinRate != 0.5 || math.Abs(s.Expectancy-0.01) > 1e-12 ||
		math.Abs(s.AvgWin-0.055) > 1e-12 || math.Abs(s.AvgLoss+0.035) > 1e-12 || s.ByReason["stop"] != 2 {
		t.Fatalf("summary = %+v", s)
	}
}

func TestCurveDrawdown(t *testing.T) {
	c := curve([]float64{100, 120, 90, 130})
	if math.Abs(c.MaxDrawdown-0.25) > 1e-12 || math.Abs(c.TotalReturn-0.30) > 1e-12 {
		t.Fatalf("curve = %+v", c)
	}
}

// always is a test strategy: every symbol signals every session, and every
// position exits at the next close. Its score is the symbol's rank.
type always struct{}

func (always) Name() string    { return "always" }
func (always) Concept() string { return "test" }
func (a always) Entries(v *strategy.View, t int) []strategy.Signal {
	var out []strategy.Signal
	for i, sym := range v.Symbols {
		b, ok := v.Bar(sym, t)
		if !ok {
			continue
		}
		out = append(out, strategy.Signal{Strategy: "always", Symbol: sym, Day: t, Date: v.Dates[t], Price: b.Close, Score: float64(-i), Primary: true})
	}
	return out
}
func (always) SignalExit(v *strategy.View, p strategy.Position, t int) (strategy.Exit, bool) {
	b, _ := v.Bar(p.Symbol, t)
	return strategy.Exit{Reason: "signal", Price: b.Close}, true
}

func flatView(n int, syms ...string) *strategy.View {
	var dates []string
	d := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for len(dates) < n {
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			dates = append(dates, d.Format("2006-01-02"))
		}
		d = d.AddDate(0, 0, 1)
	}
	bars := map[string][]market.Bar{}
	for k, sym := range append([]string{strategy.Benchmark}, syms...) {
		bs := make([]market.Bar, n)
		for i := range bs {
			c := 100 + 0.1*float64(i) + float64(k)
			bs[i] = market.Bar{Date: dates[i], Open: c, High: c, Low: c, Close: c}
		}
		bars[sym] = bs
	}
	return strategy.NewView(bars, nil)
}

func TestSleeveRespectsSlotsAndNoSameDayRebuy(t *testing.T) {
	v := flatView(260, "AAA", "BBB", "CCC")
	cfg := Defaults()
	cfg.From, cfg.Slippage = v.Dates[210], 0
	r, err := Run(always{}, v, cfg)
	if err != nil {
		t.Fatal(err)
	}
	open := map[string]int{}   // date -> positions held at that close
	exits := map[string]bool{} // symbol|date sold
	for _, tr := range r.Sleeve.Trades {
		if tr.Dollars > 25+1e-9 {
			t.Fatalf("order of $%.2f is over the $25 cap", tr.Dollars)
		}
		exits[tr.Symbol+"|"+tr.ExitDate] = true
		for _, d := range v.Dates {
			if d >= tr.EntryDate && d < tr.ExitDate {
				open[d]++
			}
		}
	}
	for d, n := range open {
		if n > 2 {
			t.Fatalf("%d positions open on %s, cap is 2", n, d)
		}
	}
	for _, tr := range r.Sleeve.Trades {
		if exits[tr.Symbol+"|"+tr.EntryDate] {
			t.Fatalf("%s rebought on %s, the day it was sold", tr.Symbol, tr.EntryDate)
		}
	}
	syms := map[string]bool{}
	for _, tr := range r.Sleeve.Trades {
		syms[tr.Symbol] = true
	}
	if !syms["CCC"] {
		t.Fatal("a slot freed by a sale should go to the next-ranked symbol")
	}
	if r.Signal.Trades == 0 || r.SPY.TotalReturn <= 0 {
		t.Fatalf("signal test or benchmark empty: %+v %+v", r.Signal, r.SPY)
	}
}

func TestGate(t *testing.T) {
	r := &Result{SplitDate: "2018-01-01",
		Signal:    Stats{Trades: 150, Expectancy: 0.004},
		FirstHalf: Stats{Trades: 70, Expectancy: 0.002}, SecondHalf: Stats{Trades: 80, Expectancy: 0.006},
		Sleeve: Sleeve{Curve: Curve{MaxDrawdown: 0.2}}, SPY: Curve{MaxDrawdown: 0.34}}
	if g := gate(r); !g.Pass {
		t.Fatalf("should pass: %v", g.Reasons)
	}
	r.SecondHalf.Expectancy = -0.001
	if g := gate(r); g.Pass {
		t.Fatal("a losing half must fail")
	}
	r.SecondHalf.Expectancy = 0.006
	r.Signal.Trades = 99
	if g := gate(r); g.Pass {
		t.Fatal("under 100 trades must fail")
	}
	r.Signal.Trades = 150
	r.Sleeve.MaxDrawdown = 0.4
	if g := gate(r); g.Pass {
		t.Fatal("a deeper drop than SPY must fail")
	}
}
