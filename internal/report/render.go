package report

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// WriteMarker opens every placeholder Claude must replace with prose. A
// report is finished when no marker remains.
const WriteMarker = "<!-- WRITE:"

// Render builds the report skeleton: Go-computed tables plus WRITE
// placeholders, one per prose section, each with guidance for the writer.
func Render(d *Data) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }

	w("# Market Recap: %s\n\n", longDate(d.Date))
	w("%s one-sentence | The whole day in one plain-English sentence a beginner understands. -->\n\n", WriteMarker)

	w("## Big picture\n\n")
	if len(d.Indexes) > 0 {
		w("| Index | Symbol | Level | Change | %% |\n|---|---|---:|---:|---:|\n")
		for _, m := range d.Indexes {
			w("| %s | %s | %s | %s | %s |\n", m.Name, m.Symbol, num(m.Price), signed(m.Change), pct(m.ChangePct))
		}
		w("\n")
	}
	if len(d.Broad) > 0 {
		w("| Fund | Symbol | Price | %% |\n|---|---|---:|---:|\n")
		for _, m := range d.Broad {
			w("| %s | %s | %s | %s |\n", m.Name, m.Symbol, money(m.Price), pct(m.ChangePct))
		}
		w("\n")
	}
	w("%s big-picture | 1-2 short paragraphs: what the major indexes did and what the VIX level means for mood. Compare large caps (SPY) with small caps (IWM). Explain any index named for the first time. -->\n\n", WriteMarker)

	w("## Sectors\n\n")
	if len(d.Sectors) > 0 {
		w("| Rank | Sector | ETF | %% |\n|---:|---|---|---:|\n")
		for i, m := range d.Sectors {
			w("| %d | %s | %s | %s |\n", i+1, m.Name, m.Symbol, pct(m.ChangePct))
		}
		w("\n")
	}
	w("%s sectors | Where money moved: leaders vs laggards and what that rotation suggests (e.g. defensive vs growth). Back up causes with linked news or say the cause is unclear. -->\n\n", WriteMarker)

	w("## Your tickers\n\n")
	if len(d.Tickers) > 0 {
		w("| Ticker | Price | Day %% | 52-wk position | RSI(14) | Analyst avg target | Upside | Buy/Hold/Sell |\n")
		w("|---|---:|---:|---:|---:|---:|---:|---|\n")
		for _, t := range d.Tickers {
			bhs := "no coverage"
			if t.HasAnalysts {
				bhs = fmt.Sprintf("%d/%d/%d", t.Buy, t.Hold, t.Sell)
			}
			w("| %s | %s | %s | %s | %s | %s | %s | %s |\n",
				t.Symbol, money(t.Price), pct(t.ChangePct), rangePos(t.RangePct), opt(t.RSI14, "%.1f"),
				optMoney(t.TargetMean), optPct(t.UpsidePct), bhs)
		}
		w("\n_52-wk position: 0%% = at its 52-week low, 100%% = at its 52-week high._\n\n")
	} else {
		w("_No followed tickers configured._\n\n")
	}
	w("%s your-tickers | A short paragraph per notable ticker (skip ones that did nothing interesting). Tie moves to news where sourced. Explain RSI or analyst targets in plain words when they stand out (e.g. RSI below 30 or above 70). Prices only: never mention holdings or quantities. -->\n\n", WriteMarker)

	w("## Biggest movers\n\n")
	if len(d.Movers) > 0 {
		w("| Ticker | Price | %% |\n|---|---:|---:|\n")
		for _, m := range d.Movers {
			w("| %s | %s | %s |\n", m.Symbol, money(m.Price), pct(m.ChangePct))
		}
		w("\n")
		w("%s movers | Pick the 3-5 most interesting movers. For each, find a news source for why it moved and link it; if none is found, say so instead of guessing. -->\n\n", WriteMarker)
	} else {
		w("_Movers list not available for this report._\n\n")
	}

	w("## Concept of the day\n\n")
	w("%s concept | Teach ONE new idea useful to a new trader, following the skill's concept-of-the-day rule; it need not relate to today's data. 1-3 short paragraphs with a worked example. Then add it to reports/concepts.json. -->\n\n", WriteMarker)

	w("## Tomorrow\n\n")
	if len(d.Earnings) > 0 {
		w("| Ticker | Date | When | EPS estimate | Yours |\n|---|---|---|---:|:---:|\n")
		for _, e := range d.Earnings {
			when := map[string]string{"am": "before open", "pm": "after close"}[e.Timing]
			if when == "" {
				when = "time not set"
			}
			date := e.Date
			if !e.Verified {
				date += " (tentative)"
			}
			yours := ""
			if e.Followed {
				yours = "★"
			}
			w("| %s | %s | %s | %s | %s |\n", e.Symbol, date, when, optMoney(e.Estimate), yours)
		}
		w("\n")
	} else {
		w("_No large-company earnings found for the next session._\n\n")
	}
	w("%s tomorrow | What to watch next session (%s): notable earnings, especially followed tickers (★). Explain what an earnings report and an EPS estimate are if not yet covered. Mention any known scheduled economic events only if found in sourced news. -->\n\n", WriteMarker, longDate(d.NextSession))

	w("## What I changed and why\n\n")
	w("%s changes | List any skills, scripts, CLAUDE.md notes, or code branches changed while producing this report, with one line on why. Write \"No changes today.\" if none. -->\n\n", WriteMarker)

	if len(d.Notes) > 0 {
		w("<details><summary>Data notes</summary>\n\n")
		for _, n := range d.Notes {
			w("- %s\n", n)
		}
		w("\n</details>\n\n")
	}
	w("---\n_Data: Robinhood MCP (%s mode), generated %s. Educational only, not financial advice._\n", d.Mode, d.GeneratedAt)
	return b.String()
}

func longDate(d string) string {
	t, err := time.Parse(dateLayout, d)
	if err != nil {
		return d
	}
	return t.Format("Monday, January 2, 2006")
}

// num formats with thousands separators and 2 decimals.
func num(v float64) string {
	neg := v < 0
	s := fmt.Sprintf("%.2f", math.Abs(v))
	intPart, frac := s[:len(s)-3], s[len(s)-3:]
	var out []byte
	for i, c := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, byte(c))
	}
	r := string(out) + frac
	if neg {
		r = "-" + r
	}
	return r
}

func money(v float64) string { return "$" + num(v) }

func signed(v float64) string {
	if v > 0 {
		return "+" + num(v)
	}
	return num(v)
}

func pct(v float64) string {
	if v > 0 {
		return fmt.Sprintf("+%.2f%%", v)
	}
	return fmt.Sprintf("%.2f%%", v)
}

func opt(n Num, format string) string {
	if !n.OK {
		return "n/a"
	}
	return fmt.Sprintf(format, n.V)
}

func optMoney(n Num) string {
	if !n.OK {
		return "n/a"
	}
	return money(n.V)
}

func optPct(n Num) string {
	if !n.OK {
		return "n/a"
	}
	return pct(n.V)
}

func rangePos(n Num) string {
	if !n.OK {
		return "n/a"
	}
	return fmt.Sprintf("%.0f%%", n.V)
}
