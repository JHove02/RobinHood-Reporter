package strategy

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// Dip is "buy the dip in an uptrend" (Larry Connors' RSI(2)).
//
//	Buy:  close > SMA(200) and RSI(2) < 10. Rank: lowest RSI(2).
//	Sell: close > SMA(5), or after 10 sessions, or stop at entry - 3 x ATR(14).
type Dip struct{}

func (Dip) Name() string { return "dip" }
func (Dip) Concept() string {
	return "Mean reversion: strong stocks that drop sharply for a few days tend to bounce back."
}

func (d Dip) Entries(v *View, t int) []Signal {
	var out []Signal
	for _, sym := range v.Symbols {
		b, has := v.Bar(sym, t)
		if !has {
			continue
		}
		s := v.S(sym)
		sma200, r2, a14 := s.SMA(200)[t], s.RSI(2)[t], s.ATR(14)[t]
		if !ok(sma200, r2, a14) || b.Close <= sma200 || r2 >= 10 {
			continue
		}
		sig := newSignal(d, v, sym, t, b.Close)
		sig.Score = -r2
		sig.Stop = b.Close - 3*a14
		sig.MaxDays = 10
		sig.Why = fmt.Sprintf("RSI(2) %.1f < 10; close %.2f above 200-day average %.2f", r2, b.Close, sma200)
		out = append(out, sig)
	}
	return out
}

func (Dip) SignalExit(v *View, p Position, t int) (Exit, bool) {
	b, _ := v.Bar(p.Symbol, t)
	sma5 := v.S(p.Symbol).SMA(5)[t]
	if ok(sma5) && b.Close > sma5 {
		return Exit{Reason: "signal", Price: b.Close, Why: fmt.Sprintf("close %.2f back above 5-day average %.2f", b.Close, sma5)}, true
	}
	return Exit{}, false
}

// Breakout is the Turtle Traders' 55/20-day channel breakout.
//
//	Buy:  close >= highest close of the previous 55 sessions. Rank: breakout size in ATR(20).
//	Sell: close < lowest low of the previous 20 sessions, or stop at entry - 2 x ATR(20).
type Breakout struct{}

func (Breakout) Name() string { return "breakout" }
func (Breakout) Concept() string {
	return "Trend following: stocks making new highs tend to keep going; let winners run and cut losers."
}

func (bo Breakout) Entries(v *View, t int) []Signal {
	var out []Signal
	for _, sym := range v.Symbols {
		b, has := v.Bar(sym, t)
		if !has {
			continue
		}
		s := v.S(sym)
		hi, a20 := s.PrevHighClose(55)[t], s.ATR(20)[t]
		if !ok(hi, a20) || a20 <= 0 || b.Close < hi {
			continue
		}
		sig := newSignal(bo, v, sym, t, b.Close)
		sig.Score = (b.Close - hi) / a20
		sig.Stop = b.Close - 2*a20
		sig.Why = fmt.Sprintf("close %.2f at a 55-day high (previous high %.2f)", b.Close, hi)
		out = append(out, sig)
	}
	return out
}

func (Breakout) SignalExit(v *View, p Position, t int) (Exit, bool) {
	b, _ := v.Bar(p.Symbol, t)
	lo := v.S(p.Symbol).PrevLowLow(20)[t]
	if ok(lo) && b.Close < lo {
		return Exit{Reason: "signal", Price: b.Close, Why: fmt.Sprintf("close %.2f below 20-day low %.2f", b.Close, lo)}, true
	}
	return Exit{}, false
}

// Momentum is 6-1 month relative-strength rotation (Jegadeesh and Titman).
//
//	Score: return from 126 to 21 sessions ago.
//	Buy:   at the first session of each week, the best-ranked positive scores
//	       the strategy doesn't hold (Primary: the top 2).
//	Sell:  at the weekly check, out of the top 10 or score <= 0; stop at entry - 15%.
type Momentum struct{}

func (Momentum) Name() string { return "momentum" }
func (Momentum) Concept() string {
	return "Relative strength: stocks that beat the market over months tend to keep beating it for a while."
}

type ranked struct {
	sym   string
	score float64
}

// ranking returns every symbol with a 6-1 month score at t, best first.
// It is cached per session: the weekly check ranks once for all positions.
func (Momentum) ranking(v *View, t int) []ranked {
	if r, ok := v.rankMemo[t]; ok {
		return r
	}
	var out []ranked
	for _, sym := range v.Symbols {
		if _, has := v.Bar(sym, t); !has {
			continue
		}
		s := v.S(sym)
		c21, c126 := s.CloseAgo(21)[t], s.CloseAgo(126)[t]
		if !ok(c21, c126) || c126 <= 0 {
			continue
		}
		out = append(out, ranked{sym, c21/c126 - 1})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].score > out[j].score })
	if v.rankMemo == nil {
		v.rankMemo = map[int][]ranked{}
	}
	v.rankMemo[t] = out
	return out
}

// WeeklyCheck reports whether session t is the first session of its week.
func WeeklyCheck(v *View, t int) bool {
	if t == 0 {
		return true
	}
	a, err1 := time.Parse("2006-01-02", v.Dates[t-1])
	b, err2 := time.Parse("2006-01-02", v.Dates[t])
	if err1 != nil || err2 != nil {
		return false
	}
	ya, wa := a.ISOWeek()
	yb, wb := b.ISOWeek()
	return ya != yb || wa != wb
}

func (m Momentum) Entries(v *View, t int) []Signal {
	if !WeeklyCheck(v, t) {
		return nil
	}
	var out []Signal
	for i, r := range m.ranking(v, t) {
		if i >= 10 || r.score <= 0 {
			break
		}
		b, _ := v.Bar(r.sym, t)
		sig := newSignal(m, v, r.sym, t, b.Close)
		sig.Score = r.score
		sig.Stop = b.Close * 0.85
		sig.Primary = i < 2
		sig.Why = fmt.Sprintf("rank %d by 6-1 month return %+.1f%%", i+1, r.score*100)
		out = append(out, sig)
	}
	return out
}

func (m Momentum) SignalExit(v *View, p Position, t int) (Exit, bool) {
	if !WeeklyCheck(v, t) {
		return Exit{}, false
	}
	b, _ := v.Bar(p.Symbol, t)
	for i, r := range m.ranking(v, t) {
		if r.sym != p.Symbol {
			continue
		}
		if i >= 10 || r.score <= 0 {
			return Exit{Reason: "signal", Price: b.Close, Why: fmt.Sprintf("rank %d, 6-1 month return %+.1f%%", i+1, r.score*100)}, true
		}
		return Exit{}, false
	}
	return Exit{Reason: "signal", Price: b.Close, Why: "no longer ranked"}, true
}

// PEAD is post-earnings announcement drift (Ball and Brown; Bernard and Thomas).
//
//	Buy:  at the gap day's close, after a report where actual EPS > estimate,
//	      the gap day opened >= 2% above the prior close and closed above its
//	      open. The gap day is the report date ("am") or the next session ("pm").
//	      Rank: EPS surprise.
//	Sell: after 20 sessions, or a close below the gap day's low.
type PEAD struct{}

func (PEAD) Name() string { return "pead" }
func (PEAD) Concept() string {
	return "Post-earnings drift: after a clear earnings beat, prices tend to keep drifting the same way for weeks."
}

// GapDay returns the session index of a report's first reaction day, or -1.
func GapDay(v *View, date, timing string) int {
	i := v.Index(date)
	switch timing {
	case "am":
	case "pm":
		if i < len(v.Dates) && v.Dates[i] == date {
			i++
		}
	default:
		return -1
	}
	if i >= len(v.Dates) {
		return -1
	}
	return i
}

func (p PEAD) Entries(v *View, t int) []Signal {
	var out []Signal
	for _, sym := range v.Symbols {
		for _, e := range v.Earnings[sym] {
			if !e.HasActual || !e.HasEst || e.Actual <= e.Estimate || GapDay(v, e.Date, e.Timing) != t {
				continue
			}
			b, has := v.Bar(sym, t)
			prev, hasPrev := v.Bar(sym, t-1)
			if !has || !hasPrev || b.Open < prev.Close*1.02 || b.Close <= b.Open {
				continue
			}
			surprise := (e.Actual - e.Estimate) / math.Max(math.Abs(e.Estimate), 0.01)
			sig := newSignal(p, v, sym, t, b.Close)
			sig.Score = surprise
			sig.MaxDays = 20
			sig.Ref = b.Low
			sig.Why = fmt.Sprintf("EPS %.2f vs estimate %.2f (%+.0f%%); opened %+.1f%% and held the gain",
				e.Actual, e.Estimate, surprise*100, (b.Open/prev.Close-1)*100)
			out = append(out, sig)
		}
	}
	return out
}

func (PEAD) SignalExit(v *View, p Position, t int) (Exit, bool) {
	b, _ := v.Bar(p.Symbol, t)
	if p.Ref > 0 && b.Close < p.Ref {
		return Exit{Reason: "signal", Price: b.Close, Why: fmt.Sprintf("close %.2f below gap-day low %.2f", b.Close, p.Ref)}, true
	}
	return Exit{}, false
}

// DataStart is the first reported earnings date in the data: the strategy
// can't be tested before it.
func (PEAD) DataStart(v *View) string {
	first := ""
	for _, es := range v.Earnings {
		for _, e := range es {
			if e.HasActual && (first == "" || e.Date < first) {
				first = e.Date
			}
		}
	}
	return first
}
