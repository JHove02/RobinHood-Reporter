package trade

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Proposal is Claude's decision for one run (docs/trading-spec.md).
type Proposal struct {
	Date          string  `json:"date"`
	Run           int     `json:"run"`
	Orders        []Order `json:"orders"`
	Skipped       []Skip  `json:"skipped"`
	Holds         []Hold  `json:"holds"`
	NoTradeReason string  `json:"no_trade_reason,omitempty"`
}

// Order is a proposed buy (from a candidate) or an early sell.
type Order struct {
	Symbol   string  `json:"symbol"`
	Side     string  `json:"side"`
	Dollars  float64 `json:"dollars,omitempty"`   // buy only
	Strategy string  `json:"strategy,omitempty"`  // buy only
	SignalID string  `json:"signal_id,omitempty"` // buy only
	Thesis   string  `json:"thesis,omitempty"`    // buy: why this candidate
	Reason   string  `json:"reason,omitempty"`    // sell: why sell before the rule says so
}

// Skip accounts for a candidate that wasn't bought.
type Skip struct {
	SignalID string `json:"signal_id"`
	Reason   string `json:"reason"`
}

// Hold accounts for an open position that isn't being sold.
type Hold struct {
	Symbol   string `json:"symbol"`
	Decision string `json:"decision"` // keep
	Reason   string `json:"reason"`
}

// Decision is the trader's verdict on one order.
type Decision struct {
	Order  Order  `json:"order"`
	Status string `json:"status"` // filled or rejected
	Reason string `json:"reason,omitempty"`
	Fill   *Fill  `json:"fill,omitempty"`
}

// CheckProposal enforces the proposal's shape: it must be for this run,
// account for every candidate and every open position, and give reasons.
// A proposal that fails is rejected whole and nothing is placed.
func CheckProposal(p Proposal, date string, run int, cands []Candidate, st State) error {
	var errs []string
	add := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	if p.Date != date || p.Run != run {
		add("proposal is for %s run %d, not %s run %d", p.Date, p.Run, date, run)
	}
	byID := map[string]Candidate{}
	for _, c := range cands {
		byID[c.ID] = c
	}
	accounted := map[string]bool{}
	sells := map[string]bool{}
	seen := map[string]bool{}
	for i, o := range p.Orders {
		where := fmt.Sprintf("orders[%d] (%s)", i, o.Symbol)
		if seen[o.Symbol] {
			add("%s: more than one order for %s", where, o.Symbol)
		}
		seen[o.Symbol] = true
		switch o.Side {
		case "buy":
			c, ok := byID[o.SignalID]
			switch {
			case !ok:
				add("%s: signal_id %q is not a candidate of this run", where, o.SignalID)
			case c.Symbol != o.Symbol || c.Strategy != o.Strategy:
				add("%s: symbol/strategy don't match signal %s (%s, %s)", where, o.SignalID, c.Symbol, c.Strategy)
			}
			if accounted[o.SignalID] {
				add("%s: signal %s is used twice", where, o.SignalID)
			}
			accounted[o.SignalID] = true
			if strings.TrimSpace(o.Thesis) == "" {
				add("%s: a buy needs a thesis", where)
			}
		case "sell":
			if !holds(st, o.Symbol) {
				add("%s: %s is not held", where, o.Symbol)
			}
			if strings.TrimSpace(o.Reason) == "" {
				add("%s: an early sell needs a reason", where)
			}
			sells[o.Symbol] = true
		default:
			add("%s: side must be buy or sell, not %q", where, o.Side)
		}
	}
	for _, s := range p.Skipped {
		if _, ok := byID[s.SignalID]; !ok {
			add("skipped: %q is not a candidate of this run", s.SignalID)
		}
		if accounted[s.SignalID] {
			add("skipped: %s is also ordered or skipped twice", s.SignalID)
		}
		if strings.TrimSpace(s.Reason) == "" {
			add("skipped: %s needs a reason", s.SignalID)
		}
		accounted[s.SignalID] = true
	}
	for _, c := range cands {
		if !accounted[c.ID] {
			add("candidate %s is neither ordered nor skipped", c.ID)
		}
	}
	held := map[string]bool{}
	for _, h := range p.Holds {
		if !holds(st, h.Symbol) {
			add("holds: %s is not held", h.Symbol)
		}
		if sells[h.Symbol] {
			add("holds: %s is also being sold", h.Symbol)
		}
		if h.Decision != "keep" {
			add("holds: %s decision must be \"keep\" (sell with an order)", h.Symbol)
		}
		if strings.TrimSpace(h.Reason) == "" {
			add("holds: %s needs a reason", h.Symbol)
		}
		held[h.Symbol] = true
	}
	for _, l := range st.Open {
		if !held[l.Symbol] && !sells[l.Symbol] {
			add("open position %s has no holds entry or sell order", l.Symbol)
		}
	}
	if len(p.Orders) == 0 && strings.TrimSpace(p.NoTradeReason) == "" {
		add("no orders, so no_trade_reason is required")
	}
	if len(errs) > 0 {
		return fmt.Errorf("%w:\n- %s", ErrInvalid, strings.Join(errs, "\n- "))
	}
	return nil
}

// orderCtx is what the validator needs to judge one order.
type orderCtx struct {
	now      time.Time
	date     string
	run      int
	lim      Limits
	st       State
	live     map[string]Candidate // fresh scan at order time
	filtered map[string]string    // fresh scan's filtered reasons, by signal ID
	quotes   map[string]Quote
	lossStop bool
}

// validateBuy checks a buy against every limit; "" means it passes. It never
// resizes an order: a buy that doesn't fit is rejected.
func validateBuy(o Order, x orderCtx) (Candidate, string) {
	if x.lossStop {
		return Candidate{}, fmt.Sprintf("loss stop: equity fell $%.0f below the start; new buys are off until the user resumes", LossStop)
	}
	if x.run != BuyRun {
		return Candidate{}, fmt.Sprintf("buys happen only at run %d", BuyRun)
	}
	c, live := x.live[o.SignalID]
	if !live {
		if why, ok := x.filtered[o.SignalID]; ok {
			return c, "signal can't be bought now: " + why
		}
		return c, "signal no longer fires at the current price"
	}
	switch {
	case o.Dollars != math.Round(o.Dollars*100)/100:
		return c, fmt.Sprintf("dollars %v has more than 2 decimals", o.Dollars)
	case o.Dollars < x.lim.OrderMin:
		return c, fmt.Sprintf("$%.2f is under the $%.2f minimum", o.Dollars, x.lim.OrderMin)
	case o.Dollars > x.lim.OrderMax:
		return c, fmt.Sprintf("$%.2f is over the $%.2f per-order limit", o.Dollars, x.lim.OrderMax)
	case len(x.st.BuysToday) >= x.lim.BuysPerDay:
		return c, fmt.Sprintf("daily buy limit (%d) reached", x.lim.BuysPerDay)
	case x.st.Deployed()+o.Dollars > x.lim.TotalMax+1e-9:
		return c, fmt.Sprintf("would deploy $%.2f, over the $%.2f total", x.st.Deployed()+o.Dollars, x.lim.TotalMax)
	case o.Dollars > x.st.Settled+1e-9:
		return c, fmt.Sprintf("$%.2f is more than the $%.2f settled cash", o.Dollars, x.st.Settled)
	case holds(x.st, o.Symbol):
		return c, "already held"
	case x.st.SoldToday[o.Symbol]:
		return c, "sold today (no same-day round trips)"
	}
	for _, f := range x.st.BuysToday {
		if f.Symbol == o.Symbol {
			return c, "already bought today"
		}
	}
	n := 0
	for _, l := range x.st.Open {
		if l.Strategy == o.Strategy {
			n++
		}
	}
	if n >= PositionsPerStrategy {
		return c, fmt.Sprintf("%s already holds %d positions", o.Strategy, PositionsPerStrategy)
	}
	q, ok := x.quotes[o.Symbol]
	if !ok {
		return c, "no quote"
	}
	if err := q.Tradeable(x.now); err != nil {
		return c, err.Error()
	}
	return c, ""
}

// validateSell checks an early (discretionary) sell.
func validateSell(o Order, x orderCtx) string {
	lot, ok := x.st.Holding(o.Symbol)
	switch {
	case !ok:
		return "not held"
	case lot.EntryDate >= x.date:
		return "bought today (no same-day round trips)"
	}
	q, ok := x.quotes[o.Symbol]
	if !ok {
		return "no quote"
	}
	if err := q.Tradeable(x.now); err != nil {
		return err.Error()
	}
	return ""
}

// paperBuy fills a dollar buy at the ask, in shares rounded down to 6 places.
func paperBuy(o Order, c Candidate, q Quote, spy float64, x orderCtx) Fill {
	return Fill{
		ID: o.SignalID, Time: x.now, Date: x.date, Run: x.run, Symbol: o.Symbol, Side: "buy",
		Shares: floorTo(o.Dollars/q.Ask, 6), Price: q.Ask, Dollars: o.Dollars, SPYPrice: spy,
		Strategy: c.Strategy, SignalID: o.SignalID, Stop: round(c.Stop, 4), MaxDays: c.MaxDays, Thesis: o.Thesis,
	}
}

// paperSell sells the whole lot at the bid; proceeds round down to the cent.
func paperSell(lot Lot, q Quote, spy float64, now time.Time, date string, run int, reason, why string) Fill {
	return Fill{
		ID: fmt.Sprintf("%s-run%d-sell-%s", date, run, lot.Symbol), Time: now, Date: date, Run: run,
		Symbol: lot.Symbol, Side: "sell", Shares: lot.Shares, Price: q.Bid, Dollars: floorTo(lot.Shares*q.Bid, 2),
		SPYPrice: spy, Strategy: lot.Strategy, SignalID: lot.SignalID, Reason: reason, Why: why,
	}
}
