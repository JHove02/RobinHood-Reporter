package trade

import (
	"context"
	"fmt"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/strategy"
)

// WatchRun is the run number recorded on fills made by Watch.
const WatchRun = 0

// Watching returns the open lots Watch would check on date: those with a
// stop, bought before today. With none, Watch needs no Robinhood call.
func Watching(led *Ledger, date string) ([]Lot, error) {
	st, err := led.StateAt(date)
	if err != nil {
		return nil, err
	}
	var out []Lot
	for _, l := range st.Open {
		if l.Stop > 0 && l.EntryDate < date {
			out = append(out, l)
		}
	}
	return out, nil
}

// WatchResult is what one watch pass did.
type WatchResult struct {
	Checked  int      `json:"checked"`
	Sold     []Fill   `json:"sold"`
	Deferred []string `json:"deferred,omitempty"`
	LossStop bool     `json:"loss_stop"`
}

// Watch is the stop check run every 15 minutes without Claude: any position
// whose last trade is at or below its stop is sold at the bid. Only stops:
// exit signals and time limits wait for BuyRun. It acts only inside the
// session (not in its first or last 15 minutes) while SPY is trading.
func (t *Trader) Watch(ctx context.Context) (*WatchResult, error) {
	now := t.now()
	sess := SessionFor(now)
	cfg, err := LoadConfig(t.ConfigPath)
	if err != nil {
		return nil, err
	}
	if cfg.Phase != 1 {
		return nil, fmt.Errorf("phase %d is not built; only phase 1 (paper) exists", cfg.Phase)
	}
	led, err := LoadLedger(t.ledgerPath())
	if err != nil {
		return nil, err
	}
	if stop, why := t.Stopped(cfg); stop {
		return nil, fmt.Errorf("%w: %s", ErrHalted, why)
	}
	if now.Weekday() == time.Saturday || now.Weekday() == time.Sunday {
		return nil, fmt.Errorf("%w: weekend", ErrSkip)
	}
	if err := InSession(now, sess); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSkip, err)
	}
	lots, err := Watching(led, sess.Date)
	if err != nil {
		return nil, err
	}
	res := &WatchResult{Checked: len(lots)}
	if len(lots) == 0 {
		return res, nil
	}
	if t.C == nil {
		return nil, fmt.Errorf("trade: no Robinhood connection")
	}
	syms := []string{strategy.Benchmark}
	for _, l := range lots {
		syms = append(syms, l.Symbol)
	}
	quotes, err := FetchQuotes(ctx, t.C, syms)
	if err != nil {
		return nil, err
	}
	spy := quotes[strategy.Benchmark]
	if !MarketOpen(spy, now, sess) {
		return nil, fmt.Errorf("%w: the market isn't open (no SPY trade in the last 10 minutes)", ErrSkip)
	}
	for _, l := range lots {
		q, ok := quotes[l.Symbol]
		if !ok || q.Last <= 0 || q.Last > l.Stop {
			continue
		}
		if err := q.Tradeable(now); err != nil {
			msg := fmt.Sprintf("%s stop deferred: %v", l.Symbol, err)
			res.Deferred = append(res.Deferred, msg)
			t.Event(sess.Date, "exit_deferred", map[string]any{"run": WatchRun, "symbol": l.Symbol, "why": msg})
			continue
		}
		why := fmt.Sprintf("last trade %.2f reached stop %.2f (watch %s)", q.Last, l.Stop, now.In(Central).Format("3:04pm"))
		f := paperSell(l, q, spy.Last, now, sess.Date, WatchRun, "stop", why)
		if led.Has(f.ID) {
			continue
		}
		led.Fills = append(led.Fills, f)
		res.Sold = append(res.Sold, f)
		t.Event(sess.Date, "fill", map[string]any{"run": WatchRun, "fill": f})
	}
	snap := &Snapshot{Now: now, Session: sess, Quotes: quotes}
	res.LossStop = t.checkLossStop(led, snap)
	if _, err := led.StateAt(sess.Date); err != nil {
		return nil, fmt.Errorf("ledger check failed, nothing saved: %w", err)
	}
	return res, led.Save(t.ledgerPath())
}
