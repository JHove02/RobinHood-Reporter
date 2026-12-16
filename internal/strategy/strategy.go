package strategy

import (
	"fmt"
	"math"
	"sort"
)

// MaxPositionsPerStrategy caps open positions per strategy ($50 of $100).
const MaxPositionsPerStrategy = 2

// Signal is a live buy signal: the strategy's buy rule is true for Symbol at
// the close of session Day.
type Signal struct {
	Strategy string  `json:"strategy"`
	Symbol   string  `json:"symbol"`
	Day      int     `json:"-"`
	Date     string  `json:"date"`
	Price    float64 `json:"price"`              // close that triggered it
	Score    float64 `json:"score"`              // higher ranks first
	Stop     float64 `json:"stop,omitempty"`     // sell if price falls to this; 0 = none
	MaxDays  int     `json:"max_days,omitempty"` // sell after this many sessions; 0 = none
	Ref      float64 `json:"ref,omitempty"`      // strategy-specific level (pead: gap-day low)
	Primary  bool    `json:"primary"`            // a standalone buy signal (momentum: top 2 only)
	Why      string  `json:"why"`                // the numbers behind it, in words
}

// Position is an open holding bought on a signal.
type Position struct {
	Signal
	EntryDay   int
	EntryPrice float64
}

// Exit is a fired sell rule. Price is the modeled fill before slippage.
type Exit struct {
	Reason string  `json:"reason"` // stop, time, signal
	Price  float64 `json:"price"`
	Why    string  `json:"why"`
}

// Strategy is one playbook entry.
type Strategy interface {
	Name() string
	Concept() string
	// Entries returns the buy signals at the close of session t, best first.
	// The market filter and the shared rules are applied by Scan.
	Entries(v *View, t int) []Signal
	// SignalExit reports a strategy-specific exit at the close of session t.
	// Stops and time limits are handled by CheckExit.
	SignalExit(v *View, p Position, t int) (Exit, bool)
}

// Starter is implemented by strategies whose data begins later than the
// requested backtest start (pead: earnings history).
type Starter interface {
	DataStart(v *View) string
}

// All returns the playbook, in docs/strategies.md order.
func All() []Strategy { return []Strategy{Dip{}, Breakout{}, Momentum{}, PEAD{}} }

// ByName finds a strategy.
func ByName(name string) (Strategy, error) {
	for _, s := range All() {
		if s.Name() == name {
			return s, nil
		}
	}
	return nil, fmt.Errorf("strategy: unknown strategy %q", name)
}

// MarketOK is the shared market filter: the benchmark closed above its
// 200-day simple moving average at session t.
func MarketOK(v *View, t int) bool {
	s := v.S(Benchmark)
	if s == nil {
		return false
	}
	b, ok := v.Bar(Benchmark, t)
	sma := s.SMA(200)[t]
	return ok && !math.IsNaN(sma) && b.Close > sma
}

// Scan returns strat's signals at session t after the shared rules: no new
// buys while the market filter is off. Best first.
func Scan(strat Strategy, v *View, t int) []Signal {
	if !MarketOK(v, t) {
		return nil
	}
	sig := strat.Entries(v, t)
	sort.SliceStable(sig, func(i, j int) bool { return sig[i].Score > sig[j].Score })
	return sig
}

// CheckExit applies a position's exits at session t, in the order they would
// happen during the day: the stop (intraday low; a gap below the stop fills
// at the open), then the strategy's close-based exit, then the time limit at
// the close. A position can't be sold on the day it was bought.
func CheckExit(strat Strategy, v *View, p Position, t int) (Exit, bool) {
	if t <= p.EntryDay {
		return Exit{}, false
	}
	b, ok := v.Bar(p.Symbol, t)
	if !ok {
		return Exit{}, false
	}
	if p.Stop > 0 && b.Low <= p.Stop {
		price := p.Stop
		if b.Open <= p.Stop {
			price = b.Open
		}
		return Exit{Reason: "stop", Price: price, Why: fmt.Sprintf("low %.2f reached stop %.2f", b.Low, p.Stop)}, true
	}
	if e, ok := strat.SignalExit(v, p, t); ok {
		return e, true
	}
	if p.MaxDays > 0 && t-p.EntryDay >= p.MaxDays {
		return Exit{Reason: "time", Price: b.Close, Why: fmt.Sprintf("held %d sessions", t-p.EntryDay)}, true
	}
	return Exit{}, false
}

func ok(xs ...float64) bool {
	for _, x := range xs {
		if math.IsNaN(x) {
			return false
		}
	}
	return true
}

func newSignal(strat Strategy, v *View, sym string, t int, price float64) Signal {
	return Signal{Strategy: strat.Name(), Symbol: sym, Day: t, Date: v.Dates[t], Price: price, Primary: true}
}
