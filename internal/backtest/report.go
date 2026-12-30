package backtest

import (
	"fmt"
	"sort"
	"strings"
)

func pct(x float64) string { return fmt.Sprintf("%+.2f%%", x*100) }

// Text renders a result for the terminal.
func (r *Result) Text() string {
	var b strings.Builder
	verdict := "PASS"
	if !r.Gate.Pass {
		verdict = "FAIL"
	}
	fmt.Fprintf(&b, "== %s  %s to %s  gate: %s\n", r.Strategy, r.From, r.To, verdict)
	s := r.Signal
	fmt.Fprintf(&b, "signal test: %d trades, win rate %.0f%%, avg win %s, avg loss %s, expectancy %s, median hold %.0f sessions\n",
		s.Trades, s.WinRate*100, pct(s.AvgWin), pct(s.AvgLoss), pct(s.Expectancy), s.MedianDays)
	fmt.Fprintf(&b, "  exits: %s\n", reasons(s.ByReason))
	fmt.Fprintf(&b, "  halves: before %s %s over %d trades; from %s %s over %d trades\n",
		r.SplitDate, pct(r.FirstHalf.Expectancy), r.FirstHalf.Trades, r.SplitDate, pct(r.SecondHalf.Expectancy), r.SecondHalf.Trades)
	sl := r.Sleeve
	fmt.Fprintf(&b, "sleeve test ($50, 2 x $25): total %s, %s a year, worst drop %.1f%%, invested %.0f%% of sessions, %d trades\n",
		pct(sl.TotalReturn), pct(sl.CAGR), sl.MaxDrawdown*100, sl.Exposure*100, sl.Stats.Trades)
	fmt.Fprintf(&b, "buy-and-hold SPY:              total %s, %s a year, worst drop %.1f%%\n",
		pct(r.SPY.TotalReturn), pct(r.SPY.CAGR), r.SPY.MaxDrawdown*100)
	for _, line := range r.Gate.Reasons {
		fmt.Fprintf(&b, "  %s\n", line)
	}
	return b.String()
}

// Markdown renders a result block for docs/strategies.md.
func (r *Result) Markdown(asOf, version string) string {
	var b strings.Builder
	verdict := "**Passed** the gate"
	if !r.Gate.Pass {
		verdict = "**Failed** the gate"
	}
	s, sl := r.Signal, r.Sleeve
	fmt.Fprintf(&b, "Backtest %s (code %s), %s to %s: %s.\n\n", asOf, version, r.From, r.To, verdict)
	fmt.Fprintf(&b, "| Test | Trades | Win rate | Avg win | Avg loss | Expectancy | Total return | Worst drop |\n|---|---|---|---|---|---|---|---|\n")
	fmt.Fprintf(&b, "| Signal (every signal) | %d | %.0f%% | %s | %s | %s | | |\n", s.Trades, s.WinRate*100, pct(s.AvgWin), pct(s.AvgLoss), pct(s.Expectancy))
	fmt.Fprintf(&b, "| Before %s | %d | %.0f%% | | | %s | | |\n", r.SplitDate, r.FirstHalf.Trades, r.FirstHalf.WinRate*100, pct(r.FirstHalf.Expectancy))
	fmt.Fprintf(&b, "| From %s | %d | %.0f%% | | | %s | | |\n", r.SplitDate, r.SecondHalf.Trades, r.SecondHalf.WinRate*100, pct(r.SecondHalf.Expectancy))
	fmt.Fprintf(&b, "| Sleeve ($50, 2 x $25) | %d | %.0f%% | %s | %s | %s | %s | %.1f%% |\n", sl.Stats.Trades, sl.Stats.WinRate*100, pct(sl.Stats.AvgWin), pct(sl.Stats.AvgLoss), pct(sl.Stats.Expectancy), pct(sl.TotalReturn), sl.MaxDrawdown*100)
	fmt.Fprintf(&b, "| Buy-and-hold SPY | | | | | | %s | %.1f%% |\n\n", pct(r.SPY.TotalReturn), r.SPY.MaxDrawdown*100)
	for _, line := range r.Gate.Reasons {
		fmt.Fprintf(&b, "- %s\n", line)
	}
	return b.String()
}

func reasons(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s %d", k, m[k]))
	}
	return strings.Join(parts, ", ")
}
