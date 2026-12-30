// Package strategy holds the trading playbook from docs/strategies.md: each
// strategy's buy signal, exits and ranking, plus the rules shared by all of
// them. The live scanner and the backtester use the same code, so a strategy
// trades exactly the way it was tested.
package strategy

import (
	"math"
	"sort"

	"github.com/JHove02/robinhood-reporter/internal/market"
)

// Benchmark is the market-filter and comparison symbol.
const Benchmark = "SPY"

// View is daily data for the universe aligned to one trading calendar (the
// benchmark's sessions). Index t is a session; Dates[t] is its date.
type View struct {
	Dates    []string
	Symbols  []string // universe, sorted; excludes the benchmark
	series   map[string]*Series
	Earnings map[string][]market.Earnings
	rankMemo map[int][]ranked
}

// Series is one symbol's bars on the view's calendar. Bars[t].Close == 0
// means no bar that session (before listing, or a halt).
type Series struct {
	Bars []market.Bar
	ind  map[string][]float64
}

// NewView aligns bars to the benchmark's calendar. bars must include the
// benchmark.
func NewView(bars map[string][]market.Bar, earnings map[string][]market.Earnings) *View {
	bench := bars[Benchmark]
	v := &View{series: map[string]*Series{}, Earnings: earnings}
	idx := map[string]int{}
	for i, b := range bench {
		v.Dates = append(v.Dates, b.Date)
		idx[b.Date] = i
	}
	for sym, bs := range bars {
		s := &Series{Bars: make([]market.Bar, len(v.Dates)), ind: map[string][]float64{}}
		for _, b := range bs {
			if i, ok := idx[b.Date]; ok {
				s.Bars[i] = b
			}
		}
		v.series[sym] = s
		if sym != Benchmark {
			v.Symbols = append(v.Symbols, sym)
		}
	}
	sort.Strings(v.Symbols)
	return v
}

// S returns a symbol's series, or nil.
func (v *View) S(sym string) *Series { return v.series[sym] }

// Bar returns the symbol's bar at t and whether it exists.
func (v *View) Bar(sym string, t int) (market.Bar, bool) {
	s := v.series[sym]
	if s == nil || t < 0 || t >= len(s.Bars) || s.Bars[t].Close == 0 {
		return market.Bar{}, false
	}
	return s.Bars[t], true
}

// Index returns the first session index on or after date, or len(Dates).
func (v *View) Index(date string) int {
	return sort.SearchStrings(v.Dates, date)
}

// --- indicators ---
//
// Each indicator is computed over the symbol's valid bars only (gaps are
// skipped, not treated as zero) and cached. NaN means not enough history.

// valid returns the indices of bars that exist.
func (s *Series) valid() []int {
	var out []int
	for i, b := range s.Bars {
		if b.Close != 0 {
			out = append(out, i)
		}
	}
	return out
}

func (s *Series) cached(key string, f func(idx []int) []float64) []float64 {
	if v, ok := s.ind[key]; ok {
		return v
	}
	idx := s.valid()
	comp := f(idx)
	out := make([]float64, len(s.Bars))
	for i := range out {
		out[i] = math.NaN()
	}
	for k, i := range idx {
		out[i] = comp[k]
	}
	s.ind[key] = out
	return out
}

func nan(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = math.NaN()
	}
	return out
}

func (s *Series) closes(idx []int) []float64 {
	c := make([]float64, len(idx))
	for k, i := range idx {
		c[k] = s.Bars[i].Close
	}
	return c
}

// SMA is the simple moving average of closes over n bars, including bar t.
func (s *Series) SMA(n int) []float64 {
	return s.cached(key("sma", n), func(idx []int) []float64 { return sma(s.closes(idx), n) })
}

// RSI is Wilder's relative strength index of closes over n bars.
func (s *Series) RSI(n int) []float64 {
	return s.cached(key("rsi", n), func(idx []int) []float64 { return rsi(s.closes(idx), n) })
}

// ATR is Wilder's average true range over n bars.
func (s *Series) ATR(n int) []float64 {
	return s.cached(key("atr", n), func(idx []int) []float64 {
		h := make([]float64, len(idx))
		l := make([]float64, len(idx))
		c := s.closes(idx)
		for k, i := range idx {
			h[k], l[k] = s.Bars[i].High, s.Bars[i].Low
		}
		return atr(h, l, c, n)
	})
}

// PrevHighClose is the highest close of the n bars before bar t (excluding t).
func (s *Series) PrevHighClose(n int) []float64 {
	return s.cached(key("phc", n), func(idx []int) []float64 { return prevExtreme(s.closes(idx), n, true) })
}

// PrevLowLow is the lowest low of the n bars before bar t (excluding t).
func (s *Series) PrevLowLow(n int) []float64 {
	return s.cached(key("pll", n), func(idx []int) []float64 {
		l := make([]float64, len(idx))
		for k, i := range idx {
			l[k] = s.Bars[i].Low
		}
		return prevExtreme(l, n, false)
	})
}

// CloseAgo is the close n valid bars before bar t.
func (s *Series) CloseAgo(n int) []float64 {
	return s.cached(key("ago", n), func(idx []int) []float64 {
		c := s.closes(idx)
		out := nan(len(c))
		for k := n; k < len(c); k++ {
			out[k] = c[k-n]
		}
		return out
	})
}

func key(name string, n int) string { return name + ":" + itoa(n) }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func sma(c []float64, n int) []float64 {
	out := nan(len(c))
	sum := 0.0
	for i, x := range c {
		sum += x
		if i >= n {
			sum -= c[i-n]
		}
		if i >= n-1 {
			out[i] = sum / float64(n)
		}
	}
	return out
}

// rsi uses Wilder's smoothing, seeded with the simple average of the first n
// changes.
func rsi(c []float64, n int) []float64 {
	out := nan(len(c))
	if len(c) <= n {
		return out
	}
	var gain, loss float64
	for i := 1; i <= n; i++ {
		d := c[i] - c[i-1]
		if d > 0 {
			gain += d
		} else {
			loss -= d
		}
	}
	gain /= float64(n)
	loss /= float64(n)
	out[n] = rsiOf(gain, loss)
	for i := n + 1; i < len(c); i++ {
		d := c[i] - c[i-1]
		g, l := 0.0, 0.0
		if d > 0 {
			g = d
		} else {
			l = -d
		}
		gain = (gain*float64(n-1) + g) / float64(n)
		loss = (loss*float64(n-1) + l) / float64(n)
		out[i] = rsiOf(gain, loss)
	}
	return out
}

func rsiOf(gain, loss float64) float64 {
	if loss == 0 {
		if gain == 0 {
			return 50
		}
		return 100
	}
	return 100 - 100/(1+gain/loss)
}

// atr uses Wilder's smoothing of the true range, seeded with the simple
// average of the first n true ranges (the first bar has no previous close).
func atr(h, l, c []float64, n int) []float64 {
	out := nan(len(c))
	if len(c) <= n {
		return out
	}
	tr := func(i int) float64 {
		return math.Max(h[i]-l[i], math.Max(math.Abs(h[i]-c[i-1]), math.Abs(l[i]-c[i-1])))
	}
	sum := 0.0
	for i := 1; i <= n; i++ {
		sum += tr(i)
	}
	a := sum / float64(n)
	out[n] = a
	for i := n + 1; i < len(c); i++ {
		a = (a*float64(n-1) + tr(i)) / float64(n)
		out[i] = a
	}
	return out
}

func prevExtreme(x []float64, n int, high bool) []float64 {
	out := nan(len(x))
	for i := n; i < len(x); i++ {
		m := x[i-n]
		for _, y := range x[i-n+1 : i] {
			if (high && y > m) || (!high && y < m) {
				m = y
			}
		}
		out[i] = m
	}
	return out
}
