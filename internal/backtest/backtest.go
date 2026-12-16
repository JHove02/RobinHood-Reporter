// Package backtest replays a strategy over history and applies the backtest
// gate from docs/strategies.md. It uses the same strategy code as live
// trading. Two tests run per strategy:
//
//   - The signal test takes every primary signal as its own equal-sized trade
//     (overlaps allowed). It measures the edge: trade count, win rate,
//     expectancy, and whether both halves of the period are positive.
//   - The sleeve test trades the strategy as it would run live: a $50 sleeve,
//     at most 2 positions of at most $25, best-ranked signals first. It gives
//     the equity curve, total return and worst drop, compared with buy-and-hold
//     SPY over the same sessions.
//
// Fills: entries at the signal session's close plus slippage; exits at the
// modeled exit price minus slippage (see strategy.CheckExit).
package backtest

import (
	"fmt"
	"math"
	"sort"

	"github.com/JHove02/robinhood-reporter/internal/strategy"
)

// Config sets the test window and costs.
type Config struct {
	From, To      string  // YYYY-MM-DD; To "" means the latest session
	Slippage      float64 // per side, e.g. 0.001 for 0.10%
	SleeveCapital float64 // $50
	OrderMax      float64 // $25
	Slots         int     // 2
	// Split divides the halves check; "" means the calendar midpoint.
	Split string
}

// Defaults returns the playbook's settings.
func Defaults() Config {
	return Config{From: "2010-01-01", Slippage: 0.001, SleeveCapital: 50, OrderMax: 25, Slots: strategy.MaxPositionsPerStrategy}
}

// Trade is one closed (or marked-at-end) trade.
type Trade struct {
	Symbol    string  `json:"symbol"`
	EntryDate string  `json:"entry_date"`
	ExitDate  string  `json:"exit_date"`
	Entry     float64 `json:"entry"`
	Exit      float64 `json:"exit"`
	Return    float64 `json:"return"` // fraction, after slippage
	Reason    string  `json:"reason"` // stop, time, signal, end
	Sessions  int     `json:"sessions"`
	Dollars   float64 `json:"dollars,omitempty"`
	ProfitUSD float64 `json:"profit_usd,omitempty"`
}

// Stats summarizes trades.
type Stats struct {
	Trades     int            `json:"trades"`
	WinRate    float64        `json:"win_rate"`
	AvgWin     float64        `json:"avg_win"`
	AvgLoss    float64        `json:"avg_loss"`
	Expectancy float64        `json:"expectancy"` // mean return per trade
	MedianDays float64        `json:"median_sessions"`
	ByReason   map[string]int `json:"by_reason"`
}

// Result is one strategy's backtest.
type Result struct {
	Strategy   string    `json:"strategy"`
	From, To   string    `json:"-"`
	Window     [2]string `json:"window"`
	SplitDate  string    `json:"split_date"`
	Signal     Stats     `json:"signal_test"`
	FirstHalf  Stats     `json:"first_half"`
	SecondHalf Stats     `json:"second_half"`
	Sleeve     Sleeve    `json:"sleeve_test"`
	SPY        Curve     `json:"spy"`
	Gate       Gate      `json:"gate"`
	Trades     []Trade   `json:"-"`
}

// Curve summarizes an equity curve.
type Curve struct {
	TotalReturn float64 `json:"total_return"`
	CAGR        float64 `json:"cagr"`
	MaxDrawdown float64 `json:"max_drawdown"`       // positive fraction, e.g. 0.34
	Exposure    float64 `json:"exposure,omitempty"` // share of sessions with a position
}

// Sleeve is the sleeve test result.
type Sleeve struct {
	Curve
	Stats  Stats   `json:"stats"`
	Trades []Trade `json:"-"`
}

// Gate is the pass/fail verdict with reasons.
type Gate struct {
	Pass    bool     `json:"pass"`
	Reasons []string `json:"reasons"`
}

// MinTrades is the gate's minimum signal-test trade count.
const MinTrades = 100

// Run backtests strat on v.
func Run(strat strategy.Strategy, v *strategy.View, cfg Config) (*Result, error) {
	from := cfg.From
	if st, ok := strat.(strategy.Starter); ok {
		if d := st.DataStart(v); d > from {
			from = d
		}
	}
	t0 := v.Index(from)
	t1 := len(v.Dates) - 1
	if cfg.To != "" {
		t1 = v.Index(cfg.To)
		if t1 >= len(v.Dates) || v.Dates[t1] > cfg.To {
			t1--
		}
	}
	if t0 >= t1 {
		return nil, fmt.Errorf("backtest: no sessions between %s and %s", from, cfg.To)
	}
	split := cfg.Split
	if split == "" {
		split = v.Dates[(t0+t1)/2]
	}
	r := &Result{Strategy: strat.Name(), From: v.Dates[t0], To: v.Dates[t1], SplitDate: split}
	r.Window = [2]string{r.From, r.To}

	r.Trades = signalTest(strat, v, t0, t1, cfg.Slippage)
	r.Signal = Summarize(r.Trades)
	var a, b []Trade
	for _, tr := range r.Trades {
		if tr.EntryDate < split {
			a = append(a, tr)
		} else {
			b = append(b, tr)
		}
	}
	r.FirstHalf, r.SecondHalf = Summarize(a), Summarize(b)
	r.Sleeve = sleeveTest(strat, v, t0, t1, cfg)
	r.SPY = benchmark(v, t0, t1)
	r.Gate = gate(r)
	return r, nil
}

func signalTest(strat strategy.Strategy, v *strategy.View, t0, t1 int, slip float64) []Trade {
	open := map[string]strategy.Position{}
	var trades []Trade
	for t := t0; t <= t1; t++ {
		for _, sym := range sortedKeys(open) {
			p := open[sym]
			if e, ok := strategy.CheckExit(strat, v, p, t); ok {
				trades = append(trades, closeTrade(v, p, t, e.Price, e.Reason, slip))
				delete(open, sym)
			}
		}
		if t == t1 {
			break
		}
		for _, s := range strategy.Scan(strat, v, t) {
			if !s.Primary {
				continue
			}
			if _, held := open[s.Symbol]; held {
				continue
			}
			open[s.Symbol] = strategy.Position{Signal: s, EntryDay: t, EntryPrice: s.Price * (1 + slip)}
		}
	}
	for _, sym := range sortedKeys(open) {
		p := open[sym]
		b, _ := lastBar(v, sym, t1)
		trades = append(trades, closeTrade(v, p, t1, b, "end", slip))
	}
	return trades
}

type slot struct {
	pos    strategy.Position
	shares float64
	cost   float64
}

func sleeveTest(strat strategy.Strategy, v *strategy.View, t0, t1 int, cfg Config) Sleeve {
	cash := cfg.SleeveCapital
	held := map[string]*slot{}
	var trades []Trade
	var equity []float64
	exposed := 0
	for t := t0; t <= t1; t++ {
		soldToday := map[string]bool{}
		for _, sym := range sortedSlotKeys(held) {
			sl := held[sym]
			if e, ok := strategy.CheckExit(strat, v, sl.pos, t); ok {
				px := e.Price * (1 - cfg.Slippage)
				cash += sl.shares * px
				tr := closeTrade(v, sl.pos, t, e.Price, e.Reason, cfg.Slippage)
				tr.Dollars, tr.ProfitUSD = sl.cost, sl.shares*px-sl.cost
				trades = append(trades, tr)
				delete(held, sym)
				soldToday[sym] = true
			}
		}
		if t < t1 {
			for _, s := range strategy.Scan(strat, v, t) {
				if len(held) >= cfg.Slots {
					break
				}
				if held[s.Symbol] != nil || soldToday[s.Symbol] {
					continue
				}
				dollars := math.Min(cfg.OrderMax, cash)
				if dollars < 1 {
					break
				}
				px := s.Price * (1 + cfg.Slippage)
				held[s.Symbol] = &slot{pos: strategy.Position{Signal: s, EntryDay: t, EntryPrice: px}, shares: dollars / px, cost: dollars}
				cash -= dollars
			}
		}
		eq := cash
		for sym, sl := range held {
			c, _ := lastBar(v, sym, t)
			eq += sl.shares * c
		}
		if len(held) > 0 {
			exposed++
		}
		equity = append(equity, eq)
	}
	for _, sym := range sortedSlotKeys(held) {
		sl := held[sym]
		c, _ := lastBar(v, sym, t1)
		tr := closeTrade(v, sl.pos, t1, c, "end", cfg.Slippage)
		tr.Dollars, tr.ProfitUSD = sl.cost, sl.shares*c*(1-cfg.Slippage)-sl.cost
		trades = append(trades, tr)
	}
	out := Sleeve{Curve: curve(equity), Stats: Summarize(trades), Trades: trades}
	out.Exposure = float64(exposed) / float64(len(equity))
	return out
}

func benchmark(v *strategy.View, t0, t1 int) Curve {
	var eq []float64
	for t := t0; t <= t1; t++ {
		c, _ := lastBar(v, strategy.Benchmark, t)
		eq = append(eq, c)
	}
	return curve(eq)
}

// lastBar returns the symbol's close at t, or its most recent close before t.
func lastBar(v *strategy.View, sym string, t int) (float64, bool) {
	for i := t; i >= 0; i-- {
		if b, ok := v.Bar(sym, i); ok {
			return b.Close, true
		}
	}
	return 0, false
}

func closeTrade(v *strategy.View, p strategy.Position, t int, price float64, reason string, slip float64) Trade {
	exit := price * (1 - slip)
	return Trade{
		Symbol: p.Symbol, EntryDate: v.Dates[p.EntryDay], ExitDate: v.Dates[t],
		Entry: p.EntryPrice, Exit: exit, Return: exit/p.EntryPrice - 1,
		Reason: reason, Sessions: t - p.EntryDay,
	}
}

func curve(eq []float64) Curve {
	if len(eq) == 0 || eq[0] <= 0 {
		return Curve{}
	}
	peak, dd := eq[0], 0.0
	for _, x := range eq {
		peak = math.Max(peak, x)
		dd = math.Max(dd, 1-x/peak)
	}
	total := eq[len(eq)-1]/eq[0] - 1
	years := float64(len(eq)) / 252
	cagr := 0.0
	if years > 0 && total > -1 {
		cagr = math.Pow(1+total, 1/years) - 1
	}
	return Curve{TotalReturn: total, CAGR: cagr, MaxDrawdown: dd}
}

// Summarize computes trade statistics.
func Summarize(trades []Trade) Stats {
	s := Stats{Trades: len(trades), ByReason: map[string]int{}}
	if len(trades) == 0 {
		return s
	}
	var wins, losses, sum float64
	var nw, nl int
	days := make([]float64, 0, len(trades))
	for _, t := range trades {
		sum += t.Return
		if t.Return > 0 {
			wins += t.Return
			nw++
		} else {
			losses += t.Return
			nl++
		}
		s.ByReason[t.Reason]++
		days = append(days, float64(t.Sessions))
	}
	s.WinRate = float64(nw) / float64(len(trades))
	if nw > 0 {
		s.AvgWin = wins / float64(nw)
	}
	if nl > 0 {
		s.AvgLoss = losses / float64(nl)
	}
	s.Expectancy = sum / float64(len(trades))
	sort.Float64s(days)
	s.MedianDays = days[len(days)/2]
	return s
}

func gate(r *Result) Gate {
	g := Gate{Pass: true}
	fail := func(format string, a ...any) {
		g.Pass = false
		g.Reasons = append(g.Reasons, "FAIL: "+fmt.Sprintf(format, a...))
	}
	okf := func(format string, a ...any) { g.Reasons = append(g.Reasons, "ok: "+fmt.Sprintf(format, a...)) }
	if r.Signal.Trades < MinTrades {
		fail("%d trades, need at least %d", r.Signal.Trades, MinTrades)
	} else {
		okf("%d trades (need %d)", r.Signal.Trades, MinTrades)
	}
	if r.Signal.Expectancy <= 0 {
		fail("expectancy %+.2f%% per trade after slippage", r.Signal.Expectancy*100)
	} else {
		okf("expectancy %+.2f%% per trade after slippage", r.Signal.Expectancy*100)
	}
	for _, h := range []struct {
		name string
		s    Stats
	}{{"before " + r.SplitDate, r.FirstHalf}, {"from " + r.SplitDate, r.SecondHalf}} {
		if h.s.Trades == 0 || h.s.Expectancy <= 0 {
			fail("%s: expectancy %+.2f%% over %d trades", h.name, h.s.Expectancy*100, h.s.Trades)
		} else {
			okf("%s: expectancy %+.2f%% over %d trades", h.name, h.s.Expectancy*100, h.s.Trades)
		}
	}
	if r.Sleeve.MaxDrawdown > r.SPY.MaxDrawdown {
		fail("sleeve worst drop %.1f%% is deeper than SPY's %.1f%%", r.Sleeve.MaxDrawdown*100, r.SPY.MaxDrawdown*100)
	} else {
		okf("sleeve worst drop %.1f%% vs SPY %.1f%%", r.Sleeve.MaxDrawdown*100, r.SPY.MaxDrawdown*100)
	}
	return g
}

func sortedKeys(m map[string]strategy.Position) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedSlotKeys(m map[string]*slot) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
