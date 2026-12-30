package trade

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Fill is one executed (paper) order. Fills are the ledger's source of
// truth: cash, positions and results are all recomputed from them.
type Fill struct {
	ID       string    `json:"id"`
	Time     time.Time `json:"time"`
	Date     string    `json:"date"` // session date
	Run      int       `json:"run"`
	Symbol   string    `json:"symbol"`
	Side     string    `json:"side"` // buy or sell
	Shares   float64   `json:"shares"`
	Price    float64   `json:"price"`
	Dollars  float64   `json:"dollars"` // buy: amount spent; sell: proceeds
	SPYPrice float64   `json:"spy_price"`

	// Buy fields: the signal and its binding exits.
	Strategy string  `json:"strategy"`
	SignalID string  `json:"signal_id,omitempty"`
	Stop     float64 `json:"stop,omitempty"`
	MaxDays  int     `json:"max_days,omitempty"`
	Thesis   string  `json:"thesis,omitempty"`

	// Sell fields.
	Reason string `json:"reason,omitempty"` // stop, time, signal, discretionary
	Why    string `json:"why,omitempty"`
}

// Event records a state change that isn't a fill.
type Event struct {
	Time time.Time `json:"time"`
	Date string    `json:"date"`
	Kind string    `json:"kind"` // loss_stop, resume
	Note string    `json:"note"`
}

// Ledger is trading/ledger.json.
type Ledger struct {
	StartingCash float64 `json:"starting_cash"`
	Fills        []Fill  `json:"fills"`
	Events       []Event `json:"events"`
}

// LoadLedger reads path; a missing file is a new paper account.
func LoadLedger(path string) (*Ledger, error) {
	l := &Ledger{StartingCash: StartingCash}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, l); err != nil {
		return nil, fmt.Errorf("trade: %s: %w", path, err)
	}
	return l, nil
}

// Save writes the ledger atomically.
func (l *Ledger) Save(path string) error {
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Has reports whether a fill with this ID exists (orders are placed once).
func (l *Ledger) Has(id string) bool {
	for _, f := range l.Fills {
		if f.ID == id {
			return true
		}
	}
	return false
}

// LossStopped reports whether the loss stop is latched (set and not resumed).
func (l *Ledger) LossStopped() bool {
	on := false
	for _, e := range l.Events {
		switch e.Kind {
		case "loss_stop":
			on = true
		case "resume":
			on = false
		}
	}
	return on
}

// Lot is an open position.
type Lot struct {
	Symbol    string  `json:"symbol"`
	Strategy  string  `json:"strategy"`
	SignalID  string  `json:"signal_id"`
	EntryDate string  `json:"entry_date"`
	Shares    float64 `json:"shares"`
	Price     float64 `json:"price"` // fill price
	Cost      float64 `json:"cost"`  // dollars spent
	Stop      float64 `json:"stop"`
	MaxDays   int     `json:"max_days"`
	SPYPrice  float64 `json:"spy_price"`
	Thesis    string  `json:"thesis"`
}

// Trade is a closed round trip.
type Trade struct {
	Lot
	ExitDate  string  `json:"exit_date"`
	ExitPrice float64 `json:"exit_price"`
	Proceeds  float64 `json:"proceeds"`
	PnL       float64 `json:"pnl"`
	Return    float64 `json:"return"`
	SPYReturn float64 `json:"spy_return"` // SPY over the same holding period
	Reason    string  `json:"reason"`
	Why       string  `json:"why"`
}

// State is the ledger replayed as of the end of session date.
type State struct {
	Date      string
	Settled   float64 // cash available to buy with
	Unsettled float64 // sale proceeds not yet settled (T+1)
	Open      []Lot
	Closed    []Trade
	BuysToday []Fill
	SoldToday map[string]bool
}

// Deployed is the cost basis of open positions.
func (s State) Deployed() float64 {
	var d float64
	for _, l := range s.Open {
		d += l.Cost
	}
	return d
}

// Holding returns the open lot in sym.
func (s State) Holding(sym string) (Lot, bool) {
	for _, l := range s.Open {
		if l.Symbol == sym {
			return l, true
		}
	}
	return Lot{}, false
}

// Equity is cash plus positions valued at price(sym); a missing price
// values the lot at cost.
func (s State) Equity(price func(sym string) (float64, bool)) float64 {
	e := s.Settled + s.Unsettled
	for _, l := range s.Open {
		if p, ok := price(l.Symbol); ok && p > 0 {
			e += l.Shares * p
		} else {
			e += l.Cost
		}
	}
	return e
}

// StateAt replays every fill up to and including session date. Sale
// proceeds settle on the next weekday (T+1).
func (l *Ledger) StateAt(date string) (State, error) {
	st := State{Date: date, Settled: l.StartingCash, SoldToday: map[string]bool{}}
	fills := append([]Fill(nil), l.Fills...)
	sort.SliceStable(fills, func(i, j int) bool { return fills[i].Time.Before(fills[j].Time) })
	open := map[string]Lot{}
	for _, f := range fills {
		if f.Date > date {
			continue
		}
		switch f.Side {
		case "buy":
			if _, dup := open[f.Symbol]; dup {
				return st, fmt.Errorf("trade: ledger: second open lot in %s (%s)", f.Symbol, f.ID)
			}
			st.Settled -= f.Dollars
			open[f.Symbol] = Lot{Symbol: f.Symbol, Strategy: f.Strategy, SignalID: f.SignalID, EntryDate: f.Date,
				Shares: f.Shares, Price: f.Price, Cost: f.Dollars, Stop: f.Stop, MaxDays: f.MaxDays, SPYPrice: f.SPYPrice, Thesis: f.Thesis}
			if f.Date == date {
				st.BuysToday = append(st.BuysToday, f)
			}
		case "sell":
			lot, ok := open[f.Symbol]
			if !ok {
				return st, fmt.Errorf("trade: ledger: sell of %s with no open lot (%s)", f.Symbol, f.ID)
			}
			if math.Abs(lot.Shares-f.Shares) > 1e-9 {
				return st, fmt.Errorf("trade: ledger: sell of %.6f %s but %.6f held (%s)", f.Shares, f.Symbol, lot.Shares, f.ID)
			}
			delete(open, f.Symbol)
			if AddSessions(f.Date, 1) <= date {
				st.Settled += f.Dollars
			} else {
				st.Unsettled += f.Dollars
			}
			t := Trade{Lot: lot, ExitDate: f.Date, ExitPrice: f.Price, Proceeds: f.Dollars,
				PnL: round(f.Dollars-lot.Cost, 2), Reason: f.Reason, Why: f.Why}
			if lot.Cost > 0 {
				t.Return = t.PnL / lot.Cost
			}
			if lot.SPYPrice > 0 && f.SPYPrice > 0 {
				t.SPYReturn = f.SPYPrice/lot.SPYPrice - 1
			}
			st.Closed = append(st.Closed, t)
			if f.Date == date {
				st.SoldToday[f.Symbol] = true
			}
		default:
			return st, fmt.Errorf("trade: ledger: fill %s has side %q", f.ID, f.Side)
		}
	}
	for _, lot := range open {
		st.Open = append(st.Open, lot)
	}
	sort.Slice(st.Open, func(i, j int) bool { return st.Open[i].Symbol < st.Open[j].Symbol })
	if st.Settled < -0.005 {
		return st, fmt.Errorf("trade: ledger: settled cash is negative (%.2f)", st.Settled)
	}
	return st, nil
}

// Score is one strategy's live scorecard.
type Score struct {
	Strategy  string  `json:"strategy"`
	Trades    int     `json:"trades"`
	Wins      int     `json:"wins"`
	AvgWin    float64 `json:"avg_win"`
	AvgLoss   float64 `json:"avg_loss"`
	Expect    float64 `json:"expectancy"` // average return per trade
	PnL       float64 `json:"pnl"`
	SPYExpect float64 `json:"spy_expectancy"` // SPY's average return over the same holds
	Rule      int     `json:"rule_exits"`
	Early     int     `json:"discretionary_exits"`
	Open      int     `json:"open"`
	Off       bool    `json:"switched_off"`
}

// Scorecards summarizes closed trades by strategy. Trades closed on or before
// a strategy's reenabled date (config) don't count toward its switch-off.
func Scorecards(st State, strategies []string, reenabled map[string]string) []Score {
	var out []Score
	for _, name := range strategies {
		sc := Score{Strategy: name}
		var win, loss, spy float64
		for _, t := range st.Closed {
			if t.Strategy != name || t.ExitDate <= reenabled[name] {
				continue
			}
			sc.Trades++
			sc.PnL += t.PnL
			sc.Expect += t.Return
			spy += t.SPYReturn
			if t.Return > 0 {
				sc.Wins++
				win += t.Return
			} else {
				loss += t.Return
			}
			if t.Reason == "discretionary" {
				sc.Early++
			} else {
				sc.Rule++
			}
		}
		if sc.Trades > 0 {
			sc.Expect /= float64(sc.Trades)
			sc.SPYExpect = spy / float64(sc.Trades)
		}
		if sc.Wins > 0 {
			sc.AvgWin = win / float64(sc.Wins)
		}
		if n := sc.Trades - sc.Wins; n > 0 {
			sc.AvgLoss = loss / float64(n)
		}
		for _, l := range st.Open {
			if l.Strategy == name {
				sc.Open++
			}
		}
		sc.Off = sc.Trades >= SwitchOffTrades && sc.Expect < 0
		out = append(out, sc)
	}
	return out
}
