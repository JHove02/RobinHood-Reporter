package trade

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/market"
	"github.com/JHove02/robinhood-reporter/internal/strategy"
)

// Snapshot is the market as one run sees it.
type Snapshot struct {
	Now     time.Time
	Session Session
	// Open: the regular session is in progress and SPY has traded today.
	Open bool
	// View holds completed daily bars plus, when Open, a provisional bar for
	// today built from each symbol's last trade. Strategies treat the current
	// price as today's close: the closest live equivalent of the backtest,
	// which acted at the close.
	View   *strategy.View
	T      int // today's session index (or the last completed one if closed)
	Quotes map[string]Quote
	// Earnings maps symbol to upcoming report dates.
	Earnings map[string][]string
	// Fractional is nil when tradability wasn't checked (no account number).
	Fractional map[string]bool
}

// MarketOpen reports whether the regular session is in progress at now,
// judged from data: SPY traded within the last 10 minutes today.
func MarketOpen(spy Quote, now time.Time, s Session) bool {
	if now.Before(s.Open) || !now.Before(s.Close) {
		return false
	}
	if spy.LastTime.IsZero() || spy.LastTime.In(Eastern).Format(dateLayout) != s.Date {
		return false
	}
	return now.Sub(spy.LastTime) < 10*time.Minute
}

// BuildView drops any bar dated today or later (a partial bar) and, when open,
// appends a provisional bar from each symbol's last trade today.
func BuildView(bars map[string][]market.Bar, quotes map[string]Quote, today string, open bool) (*strategy.View, int) {
	clean := map[string][]market.Bar{}
	for sym, bs := range bars {
		n := sort.Search(len(bs), func(i int) bool { return bs[i].Date >= today })
		clean[sym] = bs[:n:n]
		if !open {
			continue
		}
		q, ok := quotes[sym]
		if !ok || q.Last <= 0 || q.LastTime.In(Eastern).Format(dateLayout) != today {
			continue
		}
		p := q.Last
		clean[sym] = append(clean[sym], market.Bar{Date: today, Open: p, High: p, Low: p, Close: p})
	}
	v := strategy.NewView(clean, nil)
	return v, len(v.Dates) - 1
}

// ExitOrder is a binding exit that fired for an open lot.
type ExitOrder struct {
	Lot  Lot
	Exit strategy.Exit
}

// DueExits applies each open lot's strategy exits at the snapshot. With
// closeRun false only stops fire; exit signals and time limits are judged on
// the close, so they wait for BuyRun. Lots bought today are never sold (no
// same-day round trips).
func DueExits(st State, snap *Snapshot, closeRun bool) ([]ExitOrder, []string) {
	var due []ExitOrder
	var notes []string
	for _, lot := range st.Open {
		if lot.EntryDate >= snap.Session.Date {
			continue
		}
		strat, err := strategy.ByName(lot.Strategy)
		if err != nil {
			strat = stopOnly{}
			notes = append(notes, fmt.Sprintf("%s: strategy %q is no longer in the playbook; only its stop and time limit apply", lot.Symbol, lot.Strategy))
		}
		entry := snap.View.Index(lot.EntryDate)
		if entry >= len(snap.View.Dates) {
			continue
		}
		pos := strategy.Position{
			Signal:     strategy.Signal{Strategy: lot.Strategy, Symbol: lot.Symbol, Stop: lot.Stop, MaxDays: lot.MaxDays},
			EntryDay:   entry,
			EntryPrice: lot.Price,
		}
		if e, ok := strategy.CheckExit(strat, snap.View, pos, snap.T); ok && (closeRun || e.Reason == "stop") {
			due = append(due, ExitOrder{Lot: lot, Exit: e})
		}
	}
	return due, notes
}

type stopOnly struct{}

func (stopOnly) Name() string                                  { return "retired" }
func (stopOnly) Concept() string                               { return "" }
func (stopOnly) Entries(*strategy.View, int) []strategy.Signal { return nil }
func (stopOnly) SignalExit(*strategy.View, strategy.Position, int) (strategy.Exit, bool) {
	return strategy.Exit{}, false
}

// Candidate is a live buy signal Claude may choose.
type Candidate struct {
	ID string `json:"signal_id"`
	strategy.Signal
	Concept string  `json:"concept"`
	Bid     float64 `json:"bid"`
	Ask     float64 `json:"ask"`
	Spread  float64 `json:"spread_pct"`
}

// Filtered is a signal that fired but can't be bought now, and why. Filtered
// signals need no entry in a proposal.
type Filtered struct {
	Strategy string `json:"strategy"`
	Symbol   string `json:"symbol"`
	Reason   string `json:"reason"`
}

// SignalID names a signal for one run.
func SignalID(date string, run int, strat, sym string) string {
	return fmt.Sprintf("%s-run%d-%s-%s", date, run, strat, sym)
}

// ScanSignals finds every enabled strategy's primary signals at the snapshot
// and splits them into buyable candidates and filtered ones.
func ScanSignals(snap *Snapshot, st State, lim Limits, scores []Score, universe []string, run int) ([]Candidate, []Filtered, bool) {
	marketOK := strategy.MarketOK(snap.View, snap.T)
	off := map[string]bool{}
	for _, s := range scores {
		off[s.Strategy] = s.Off
	}
	inUniverse := map[string]bool{}
	for _, s := range universe {
		inUniverse[s] = true
	}
	perStrategy := map[string]int{}
	for _, l := range st.Open {
		perStrategy[l.Strategy]++
	}
	boughtToday := map[string]bool{}
	for _, f := range st.BuysToday {
		boughtToday[f.Symbol] = true
	}
	var cands []Candidate
	var filtered []Filtered
	for _, strat := range strategy.All() {
		name := strat.Name()
		for _, sig := range strategy.Scan(strat, snap.View, snap.T) {
			if !sig.Primary {
				continue
			}
			reason := ""
			q, hasQ := snap.Quotes[sig.Symbol]
			switch {
			case run != BuyRun:
				reason = fmt.Sprintf("buys happen only at run %d (%s CT)", BuyRun, RunTimes[BuyRun-1])
			case !contains(lim.Strategies, name):
				reason = "strategy not enabled for trading"
			case off[name]:
				reason = "strategy switched off by its scorecard"
			case !inUniverse[sig.Symbol]:
				reason = "not in config/universe.json"
			case snap.Fractional != nil && !snap.Fractional[sig.Symbol]:
				reason = "not fractionally tradable in this account"
			case boughtToday[sig.Symbol]:
				reason = "already bought today"
			case st.SoldToday[sig.Symbol]:
				reason = "sold today (no same-day round trips)"
			case holds(st, sig.Symbol):
				reason = "already held"
			case perStrategy[name] >= PositionsPerStrategy:
				reason = fmt.Sprintf("strategy already holds %d positions", PositionsPerStrategy)
			case len(st.BuysToday) >= lim.BuysPerDay:
				reason = fmt.Sprintf("daily buy limit (%d) reached", lim.BuysPerDay)
			case reportsSoon(snap.Earnings[sig.Symbol], snap.Session.Date):
				reason = fmt.Sprintf("reports earnings within %d sessions", EarningsBlackout)
			case !hasQ:
				reason = "no quote"
			}
			if reason == "" {
				if err := q.Tradeable(snap.Now); err != nil {
					reason = err.Error()
				}
			}
			if reason != "" {
				filtered = append(filtered, Filtered{Strategy: name, Symbol: sig.Symbol, Reason: reason})
				continue
			}
			cands = append(cands, Candidate{
				ID: SignalID(snap.Session.Date, run, name, sig.Symbol), Signal: sig, Concept: strat.Concept(),
				Bid: q.Bid, Ask: q.Ask, Spread: round(q.Spread()*100, 3),
			})
		}
	}
	return cands, filtered, marketOK
}

func holds(st State, sym string) bool { _, ok := st.Holding(sym); return ok }

// reportsSoon: a report dated today through EarningsBlackout sessions ahead.
func reportsSoon(dates []string, today string) bool {
	end := AddSessions(today, EarningsBlackout)
	for _, d := range dates {
		if d >= today && d <= end {
			return true
		}
	}
	return false
}

func round(x float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(x*p) / p
}

// floorTo rounds x down to places decimals.
func floorTo(x float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Floor(x*p+1e-9) / p
}
