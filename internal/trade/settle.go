package trade

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/market"
	"github.com/JHove02/robinhood-reporter/internal/strategy"
)

// Daily is trading/daily/DATE.json: the day's record for the report.
type Daily struct {
	Date       string           `json:"date"`
	Phase      int              `json:"phase"`
	Account    AccountView      `json:"account"`
	SPYClose   float64          `json:"spy_close"`
	SPYStart   float64          `json:"spy_at_first_trade,omitempty"`
	SPYEquity  float64          `json:"spy_equity,omitempty"` // the starting cash, had it bought SPY at the first trade
	Positions  []PositionView   `json:"positions"`
	Fills      []Fill           `json:"fills"`
	Runs       []RunResult      `json:"runs"`
	Events     []map[string]any `json:"events"` // missed runs, invalid proposals, deferred exits, halts
	Scorecards []Score          `json:"scorecards"`
	Ledger     string           `json:"ledger_check"`
}

// Settle records session date after the close: positions at closing prices,
// the day's fills and decisions, and the scorecards. It re-runs safely.
func (t *Trader) Settle(ctx context.Context, date string) (*Daily, error) {
	now := t.now()
	if date == "" {
		date = SessionFor(now).Date
	}
	sess := SessionFor(mustDate(date))
	if date == SessionFor(now).Date && now.Before(sess.Close.Add(5*time.Minute)) {
		return nil, fmt.Errorf("%w: settle runs after the close (%s)", ErrSkip, sess.Close.Add(5*time.Minute).In(Central).Format("3:04pm MST"))
	}
	cfg, err := LoadConfig(t.ConfigPath)
	if err != nil {
		return nil, err
	}
	led, err := LoadLedger(t.ledgerPath())
	if err != nil {
		return nil, err
	}
	st, err := led.StateAt(date)
	if err != nil {
		return nil, fmt.Errorf("ledger check failed: %w", err)
	}
	if t.C == nil {
		return nil, fmt.Errorf("trade: no Robinhood connection")
	}
	syms := []string{strategy.Benchmark}
	for _, l := range st.Open {
		syms = append(syms, l.Symbol)
	}
	quotes, err := FetchQuotes(ctx, t.C, syms)
	if err != nil {
		return nil, err
	}
	// Same day: the quote's close. An earlier day (a catch-up report): that
	// session's daily bar.
	var bars map[string][]market.Bar
	if q := quotes[strategy.Benchmark]; q.PrevCloseDate != date && q.LastTime.In(Eastern).Format(dateLayout) != date {
		store := market.NewStore(t.path("cache", "live"), t.C)
		store.Now = t.now
		if bars, err = store.Bars(ctx, syms, mustDate(date).AddDate(0, 0, -10).Format(dateLayout)); err != nil {
			return nil, err
		}
	}
	closeOf := func(s string) (float64, bool) {
		q, ok := quotes[s]
		switch {
		case ok && q.PrevCloseDate == date:
			return q.PrevClose, true
		case ok && q.LastTime.In(Eastern).Format(dateLayout) == date:
			return q.Last, true
		}
		for _, b := range bars[s] {
			if b.Date == date {
				return b.Close, true
			}
		}
		return 0, false
	}
	spy, ok := closeOf(strategy.Benchmark)
	if !ok {
		return nil, fmt.Errorf("%w: no SPY close for %s (not a trading day?)", ErrSkip, date)
	}
	lim := cfg.Limits()
	d := &Daily{
		Date: date, Phase: cfg.Phase, Account: account(led, st, lim, closeOf), SPYClose: spy,
		Positions: positions(st, closeOf, nil, 0), Scorecards: Scorecards(st, EnabledStrategies, cfg.Reenabled),
		Ledger: fmt.Sprintf("ok: %d fills replayed", len(led.Fills)),
	}
	for i := range d.Positions {
		d.Positions[i].Sessions = sessionsBetween(d.Positions[i].EntryDate, date)
	}
	for _, f := range led.Fills {
		if f.Date == date {
			d.Fills = append(d.Fills, f)
		}
	}
	if len(led.Fills) > 0 && led.Fills[0].SPYPrice > 0 {
		d.SPYStart = led.Fills[0].SPYPrice
		d.SPYEquity = round(led.StartingCash*spy/d.SPYStart, 2)
	}
	for run := 1; run <= len(RunTimes); run++ {
		var r RunResult
		if readFile(t.RunPath("results", date, run), &r) == nil {
			d.Runs = append(d.Runs, r)
		}
	}
	d.Events = t.events(date, "missed", "closed", "halted", "proposal_invalid", "exit_deferred", "loss_stop")
	if d.Positions == nil {
		d.Positions = []PositionView{}
	}
	return d, writeFile(t.path("daily", date+".json"), d)
}

func (t *Trader) events(date string, kinds ...string) []map[string]any {
	var out []map[string]any
	f, err := os.Open(t.path("log", date+".jsonl"))
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) == nil && contains(kinds, fmt.Sprint(m["kind"])) {
			out = append(out, m)
		}
	}
	return out
}

func mustDate(date string) time.Time {
	t, err := time.ParseInLocation(dateLayout, date, Eastern)
	if err != nil {
		return time.Now()
	}
	return t.Add(12 * time.Hour)
}

// sessionsBetween counts weekdays after from up to and including to.
func sessionsBetween(from, to string) int {
	n := 0
	for d := from; d < to; n++ {
		d = AddSessions(d, 1)
		if d > to {
			break
		}
	}
	return n
}

// Markdown renders the day for the daily report's Trades section.
func (d *Daily) Markdown() string {
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f, a...) }
	a := d.Account
	w("Paper trading (phase %d): no real money. Equity **$%.2f** (started at $%.2f, %+.2f%%).",
		d.Phase, a.Equity, a.Start, (a.Equity/a.Start-1)*100)
	if d.SPYEquity > 0 {
		w(" The same $%.0f in SPY since the first trade: $%.2f (%+.2f%%).", a.Start, d.SPYEquity, (d.SPYEquity/a.Start-1)*100)
	}
	w("\nCash: $%.2f settled, $%.2f settling. Invested: $%.2f in %d positions.", a.Settled, a.Unsettled, a.Deployed, len(d.Positions))
	if a.LossStop {
		w(" **Loss stop is on: no new buys until the user resumes.**")
	}
	w("\n\n")
	if len(d.Fills) > 0 {
		w("| Run | Action | Stock | Strategy | Dollars | Price | Why |\n|---|---|---|---|---|---|---|\n")
		for _, f := range d.Fills {
			why := f.Thesis
			if f.Side == "sell" {
				why = f.Reason + ": " + f.Why
			}
			w("| %d | %s | %s | %s | $%.2f | %.2f | %s |\n", f.Run, f.Side, f.Symbol, f.Strategy, f.Dollars, f.Price, oneLine(why))
		}
		w("\n")
	} else {
		w("No trades today.\n\n")
	}
	for _, r := range d.Runs {
		w("- Run %d:", r.Run)
		if len(r.Proposal.Orders) == 0 {
			w(" no trade (%s).", oneLine(r.Proposal.NoTradeReason))
		}
		for _, dec := range r.Decisions {
			if dec.Status == "rejected" {
				w(" Rejected %s %s: %s.", dec.Order.Side, dec.Order.Symbol, dec.Reason)
			}
		}
		for _, s := range r.Proposal.Skipped {
			w(" Skipped %s: %s.", s.SignalID, oneLine(s.Reason))
		}
		w("\n")
	}
	for _, e := range d.Events {
		w("- %v: %v%v\n", e["kind"], e["why"], e["note"])
	}
	if len(d.Positions) > 0 {
		w("\n| Stock | Strategy | Bought | Cost | Value | P&L | Sessions | Exit rule |\n|---|---|---|---|---|---|---|---|\n")
		for _, p := range d.Positions {
			w("| %s | %s | %s | $%.2f | $%.2f | %+.2f%% | %d | %s |\n", p.Symbol, p.Strategy, p.EntryDate, p.Cost, p.Value, p.Return*100, p.Sessions, p.Exit)
		}
	}
	w("\n| Strategy | Closed trades | Win rate | Avg win | Avg loss | Expectancy | SPY, same holds | Open | Status |\n|---|---|---|---|---|---|---|---|---|\n")
	for _, s := range d.Scorecards {
		status := "on"
		if s.Off {
			status = "switched off"
		}
		wr := "-"
		if s.Trades > 0 {
			wr = fmt.Sprintf("%.0f%%", float64(s.Wins)/float64(s.Trades)*100)
		}
		w("| %s | %d | %s | %+.2f%% | %+.2f%% | %+.2f%% | %+.2f%% | %d | %s |\n",
			s.Strategy, s.Trades, wr, s.AvgWin*100, s.AvgLoss*100, s.Expect*100, s.SPYExpect*100, s.Open, status)
	}
	w("\nLedger check: %s.\n", d.Ledger)
	return b.String()
}

func oneLine(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(s), "\n", " "), "|", "/")
}
