package trade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/market"
	"github.com/JHove02/robinhood-reporter/internal/strategy"
)

// Errors that map to exit codes in cmd/trader.
var (
	// ErrSkip: not a time to act (outside the run window, market closed,
	// missed run). Nothing happened; the next run goes ahead.
	ErrSkip = errors.New("skipped")
	// ErrHalted: the kill switch is on. Nothing is placed.
	ErrHalted = errors.New("halted")
	// ErrInvalid: the proposal's shape is wrong. Nothing is placed; it may
	// be fixed and run again inside the window.
	ErrInvalid = errors.New("invalid proposal")
)

// Trader runs the daily paper-trading loop. All market data comes through C,
// the guarded MCP client; it never calls an order tool.
type Trader struct {
	Dir          string // trading/
	ConfigPath   string // config/trading.local.json
	UniversePath string // config/universe.json
	C            market.Caller
	Now          func() time.Time
	Log          io.Writer // progress lines; nil discards
}

func (t *Trader) now() time.Time {
	if t.Now != nil {
		return t.Now()
	}
	return time.Now()
}

func (t *Trader) logf(f string, a ...any) {
	if t.Log != nil {
		fmt.Fprintf(t.Log, f+"\n", a...)
	}
}

func (t *Trader) path(parts ...string) string {
	return filepath.Join(append([]string{t.Dir}, parts...)...)
}

// RunPath is trading/<kind>/DATE/run-N.json.
func (t *Trader) RunPath(kind, date string, run int) string {
	return t.path(kind, date, fmt.Sprintf("run-%d.json", run))
}

func (t *Trader) ledgerPath() string { return t.path("ledger.json") }

// Stopped reports the kill switch: trading/STOP exists or enabled is false.
func (t *Trader) Stopped(cfg Config) (bool, string) {
	if !cfg.On() {
		return true, "enabled is false in " + t.ConfigPath
	}
	if b, err := os.ReadFile(t.path("STOP")); err == nil {
		return true, "trading/STOP exists: " + strings.TrimSpace(string(b))
	}
	return false, ""
}

// Event appends one line to trading/log/DATE.jsonl.
func (t *Trader) Event(date string, kind string, fields map[string]any) {
	rec := map[string]any{"time": t.now().Format(time.RFC3339), "kind": kind}
	for k, v := range fields {
		rec[k] = v
	}
	b, _ := json.Marshal(rec)
	p := t.path("log", date+".jsonl")
	if os.MkdirAll(filepath.Dir(p), 0o755) != nil {
		return
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	f.Write(append(b, '\n'))
}

// begin loads config and ledger and applies the checks every acting command
// shares: phase, kill switch, run window, market open.
func (t *Trader) begin(run int) (Config, *Ledger, Session, error) {
	now := t.now()
	sess := SessionFor(now)
	cfg, err := LoadConfig(t.ConfigPath)
	if err != nil {
		return cfg, nil, sess, err
	}
	if cfg.Phase != 1 {
		return cfg, nil, sess, fmt.Errorf("phase %d is not built; only phase 1 (paper) exists", cfg.Phase)
	}
	led, err := LoadLedger(t.ledgerPath())
	if err != nil {
		return cfg, nil, sess, err
	}
	if stop, why := t.Stopped(cfg); stop {
		t.Event(sess.Date, "halted", map[string]any{"run": run, "why": why})
		return cfg, led, sess, fmt.Errorf("%w: %s", ErrHalted, why)
	}
	if now.Weekday() == time.Saturday || now.Weekday() == time.Sunday {
		return cfg, led, sess, fmt.Errorf("%w: weekend", ErrSkip)
	}
	if err := CheckWindow(now, run, sess); err != nil {
		t.Event(sess.Date, "missed", map[string]any{"run": run, "why": err.Error()})
		return cfg, led, sess, fmt.Errorf("%w: %v", ErrSkip, err)
	}
	return cfg, led, sess, nil
}

// snapshot fetches quotes, bars, earnings and tradability. With open false
// (a preview), no provisional bar is added.
func (t *Trader) snapshot(ctx context.Context, cfg Config, led *Ledger, requireOpen bool) (*Snapshot, []string, error) {
	if t.C == nil {
		return nil, nil, errors.New("trade: no Robinhood connection")
	}
	now := t.now()
	sess := SessionFor(now)
	u, err := market.LoadUniverse(t.UniversePath)
	if err != nil {
		return nil, nil, err
	}
	st, err := led.StateAt(sess.Date)
	if err != nil {
		return nil, nil, err
	}
	syms := append([]string(nil), u.Symbols...)
	for _, l := range st.Open {
		if !contains(syms, l.Symbol) {
			syms = append(syms, l.Symbol)
		}
	}
	quotes, err := FetchQuotes(ctx, t.C, append(syms, strategy.Benchmark))
	if err != nil {
		return nil, nil, err
	}
	spy, ok := quotes[strategy.Benchmark]
	if !ok {
		return nil, nil, errors.New("trade: no SPY quote")
	}
	open := MarketOpen(spy, now, sess)
	if requireOpen && !open {
		t.Event(sess.Date, "closed", map[string]any{"why": "SPY has not traded in the last 10 minutes"})
		return nil, nil, fmt.Errorf("%w: the market isn't open (no SPY trade in the last 10 minutes)", ErrSkip)
	}
	through := spy.PrevCloseDate // the last completed session
	store := market.NewStore(t.path("cache", "live"), t.C)
	store.Now = t.now
	store.Log = func(f string, a ...any) { t.logf(f, a...) }
	start := now.AddDate(0, 0, -550).Format(dateLayout)
	all := append(syms, strategy.Benchmark)
	bars, err := store.Bars(ctx, all, start)
	if err != nil {
		return nil, nil, err
	}
	var notes []string
	if requireOpen && lastThrough(bars[strategy.Benchmark], through) < through {
		t.logf("cached bars end before %s; refetching", through)
		store.Refresh = true
		if bars, err = store.Bars(ctx, all, start); err != nil {
			return nil, nil, err
		}
	}
	if last := lastThrough(bars[strategy.Benchmark], through); last < through {
		// Scanning without the last completed session would silently use
		// stale indicators, so an acting run refuses.
		msg := fmt.Sprintf("Robinhood hasn't published the %s daily bar yet (latest is %s)", through, last)
		if requireOpen {
			return nil, nil, errors.New("trade: " + msg)
		}
		notes = append(notes, msg+"; this preview uses the "+last+" close")
	}
	if bad := market.Validate(bars); len(bad) > 0 {
		return nil, nil, fmt.Errorf("trade: bad price data: %s", strings.Join(bad, "; "))
	}
	for sym, bs := range bars {
		n := sort.Search(len(bs), func(i int) bool { return bs[i].Date > through })
		bars[sym] = bs[:n:n]
	}
	view, ti := BuildView(bars, quotes, sess.Date, open)
	earn, err := FetchUpcomingEarnings(ctx, t.C, syms, sess.Date)
	if err != nil {
		return nil, nil, err
	}
	snap := &Snapshot{Now: now, Session: sess, Open: open, View: view, T: ti, Quotes: quotes, Earnings: earn}
	if cfg.AccountNumber != "" {
		if snap.Fractional, err = FetchFractional(ctx, t.C, cfg.AccountNumber, u.Symbols); err != nil {
			return nil, nil, err
		}
	} else {
		notes = append(notes, "fractional tradability not checked: no account_number in "+t.ConfigPath)
	}
	return snap, notes, nil
}

// lastThrough is the latest bar date on or before date.
func lastThrough(bs []market.Bar, date string) string {
	last := ""
	for _, b := range bs {
		if b.Date <= date && b.Date > last {
			last = b.Date
		}
	}
	return last
}

func spyLast(snap *Snapshot) float64 { return snap.Quotes[strategy.Benchmark].Last }

// SyncResult is what a sync did.
type SyncResult struct {
	Sold     []Fill   `json:"sold"`
	Deferred []string `json:"deferred,omitempty"`
	Notes    []string `json:"notes,omitempty"`
	LossStop bool     `json:"loss_stop"`
}

// Sync applies binding exits for run n: every open position whose stop, time
// limit or exit signal has fired is sold at the bid.
func (t *Trader) Sync(ctx context.Context, run int) (*SyncResult, error) {
	cfg, led, sess, err := t.begin(run)
	if err != nil {
		return nil, err
	}
	snap, notes, err := t.snapshot(ctx, cfg, led, true)
	if err != nil {
		return nil, err
	}
	res, err := t.sync(led, snap, run)
	if err != nil {
		return nil, err
	}
	res.Notes = append(notes, res.Notes...)
	_ = sess
	return res, led.Save(t.ledgerPath())
}

func (t *Trader) sync(led *Ledger, snap *Snapshot, run int) (*SyncResult, error) {
	date := snap.Session.Date
	st, err := led.StateAt(date)
	if err != nil {
		return nil, err
	}
	res := &SyncResult{}
	due, notes := DueExits(st, snap, run == BuyRun)
	res.Notes = notes
	for _, d := range due {
		id := fmt.Sprintf("%s-run%d-sell-%s", date, run, d.Lot.Symbol)
		if led.Has(id) {
			continue
		}
		q := snap.Quotes[d.Lot.Symbol]
		if err := q.Tradeable(snap.Now); err != nil {
			msg := fmt.Sprintf("%s %s exit deferred to the next run: %v", d.Lot.Symbol, d.Exit.Reason, err)
			res.Deferred = append(res.Deferred, msg)
			t.Event(date, "exit_deferred", map[string]any{"run": run, "symbol": d.Lot.Symbol, "why": msg})
			continue
		}
		f := paperSell(d.Lot, q, spyLast(snap), snap.Now, date, run, d.Exit.Reason, d.Exit.Why)
		led.Fills = append(led.Fills, f)
		res.Sold = append(res.Sold, f)
		t.Event(date, "fill", map[string]any{"run": run, "fill": f})
	}
	res.LossStop = t.checkLossStop(led, snap)
	return res, nil
}

// checkLossStop latches the loss stop when equity at the bid falls LossStop
// below the starting cash.
func (t *Trader) checkLossStop(led *Ledger, snap *Snapshot) bool {
	if led.LossStopped() {
		return true
	}
	st, err := led.StateAt(snap.Session.Date)
	if err != nil {
		return false
	}
	eq := st.Equity(func(s string) (float64, bool) { q, ok := snap.Quotes[s]; return q.Bid, ok })
	if eq > led.StartingCash-LossStop {
		return false
	}
	e := Event{Time: snap.Now, Date: snap.Session.Date, Kind: "loss_stop",
		Note: fmt.Sprintf("equity $%.2f is $%.2f below the $%.2f start", eq, led.StartingCash-eq, led.StartingCash)}
	led.Events = append(led.Events, e)
	t.Event(snap.Session.Date, "loss_stop", map[string]any{"note": e.Note})
	return true
}

// Candidates is trading/candidates/DATE/run-N.json: everything Claude needs
// to decide one run.
type Candidates struct {
	Date        string         `json:"date"`
	Run         int            `json:"run"`
	Generated   time.Time      `json:"generated"`
	Phase       int            `json:"phase"`
	Preview     bool           `json:"preview,omitempty"`
	MarketOpen  bool           `json:"market_open"`
	MarketOK    bool           `json:"market_filter_ok"` // SPY above its 200-day average
	SPY         float64        `json:"spy"`
	SPYSMA200   float64        `json:"spy_sma200"`
	Account     AccountView    `json:"account"`
	Sync        *SyncResult    `json:"sync,omitempty"`
	Positions   []PositionView `json:"positions"`
	Signals     []Candidate    `json:"candidates"`
	Filtered    []Filtered     `json:"filtered"`
	Scorecards  []Score        `json:"scorecards"`
	Notes       []string       `json:"notes,omitempty"`
	ProposalTo  string         `json:"proposal_path"`
	Instruction string         `json:"instruction"`
}

// AccountView summarizes the paper account.
type AccountView struct {
	Start     float64 `json:"starting_cash"`
	Settled   float64 `json:"settled_cash"`
	Unsettled float64 `json:"unsettled_cash"`
	Deployed  float64 `json:"deployed"`
	Equity    float64 `json:"equity"`
	BuysLeft  int     `json:"buys_left_today"`
	RoomLeft  float64 `json:"room_left"` // under the total limit
	OrderMax  float64 `json:"order_max"`
	OrderMin  float64 `json:"order_min"`
	LossStop  bool    `json:"loss_stop"`
}

// PositionView is an open lot at the current price.
type PositionView struct {
	Lot
	Price    float64 `json:"price"`
	Value    float64 `json:"value"`
	PnL      float64 `json:"pnl"`
	Return   float64 `json:"return"`
	Sessions int     `json:"sessions_held"`
	Exit     string  `json:"exit_rule"`
}

func account(led *Ledger, st State, lim Limits, price func(string) (float64, bool)) AccountView {
	return AccountView{
		Start: led.StartingCash, Settled: round(st.Settled, 2), Unsettled: round(st.Unsettled, 2),
		Deployed: round(st.Deployed(), 2), Equity: round(st.Equity(price), 2),
		BuysLeft: max(0, lim.BuysPerDay-len(st.BuysToday)), RoomLeft: round(max(0, lim.TotalMax-st.Deployed()), 2),
		OrderMax: lim.OrderMax, OrderMin: lim.OrderMin, LossStop: led.LossStopped(),
	}
}

func positions(st State, price func(string) (float64, bool), view *strategy.View, ti int) []PositionView {
	var out []PositionView
	for _, l := range st.Open {
		pv := PositionView{Lot: l}
		if p, ok := price(l.Symbol); ok && p > 0 {
			pv.Price = p
			pv.Value = round(l.Shares*p, 2)
			pv.PnL = round(pv.Value-l.Cost, 2)
			pv.Return = round(pv.PnL/l.Cost, 4)
		}
		if view != nil {
			pv.Sessions = ti - view.Index(l.EntryDate)
		}
		pv.Exit = exitRule(l)
		out = append(out, pv)
	}
	return out
}

func exitRule(l Lot) string {
	parts := []string{}
	if l.Stop > 0 {
		parts = append(parts, fmt.Sprintf("stop %.2f", l.Stop))
	}
	if l.MaxDays > 0 {
		parts = append(parts, fmt.Sprintf("sell after %d sessions", l.MaxDays))
	}
	switch l.Strategy {
	case "dip":
		parts = append(parts, "sell when the close is back above the 5-day average")
	case "breakout":
		parts = append(parts, "sell on a close below the 20-day low")
	case "momentum":
		parts = append(parts, "weekly: sell if out of the top 10 or 6-1 month return turns negative")
	}
	return strings.Join(parts, "; ")
}

// Scan syncs run n, then writes the run's candidates file and returns it.
// preview scans without acting: no window or market checks, no sells, and
// nothing written.
func (t *Trader) Scan(ctx context.Context, run int, preview bool) (*Candidates, string, error) {
	var cfg Config
	var led *Ledger
	var err error
	if preview {
		if cfg, err = LoadConfig(t.ConfigPath); err != nil {
			return nil, "", err
		}
		if led, err = LoadLedger(t.ledgerPath()); err != nil {
			return nil, "", err
		}
	} else if cfg, led, _, err = t.begin(run); err != nil {
		return nil, "", err
	}
	snap, notes, err := t.snapshot(ctx, cfg, led, !preview)
	if err != nil {
		return nil, "", err
	}
	date := snap.Session.Date
	var sres *SyncResult
	if !preview {
		if sres, err = t.sync(led, snap, run); err != nil {
			return nil, "", err
		}
		if err := led.Save(t.ledgerPath()); err != nil {
			return nil, "", err
		}
	}
	st, err := led.StateAt(date)
	if err != nil {
		return nil, "", err
	}
	u, err := market.LoadUniverse(t.UniversePath)
	if err != nil {
		return nil, "", err
	}
	lim := cfg.Limits()
	scores := Scorecards(st, EnabledStrategies, cfg.Reenabled)
	cands, filtered, mok := ScanSignals(snap, st, lim, scores, u.Symbols, run)
	if led.LossStopped() {
		for _, c := range cands {
			filtered = append(filtered, Filtered{Strategy: c.Strategy, Symbol: c.Symbol, Reason: "loss stop is on: no new buys"})
		}
		cands = nil
	}
	bid := func(s string) (float64, bool) { q, ok := snap.Quotes[s]; return q.Bid, ok }
	spyBar, _ := snap.View.Bar(strategy.Benchmark, snap.T)
	c := &Candidates{
		Date: date, Run: run, Generated: snap.Now, Phase: cfg.Phase, Preview: preview, MarketOpen: snap.Open,
		MarketOK: mok, SPY: spyBar.Close, SPYSMA200: round(snap.View.S(strategy.Benchmark).SMA(200)[snap.T], 2),
		Account: account(led, st, lim, bid), Sync: sres, Positions: positions(st, bid, snap.View, snap.T),
		Signals: cands, Filtered: filtered, Scorecards: scores, Notes: notes,
		ProposalTo: filepath.ToSlash(t.RunPath("proposals", date, run)),
		Instruction: "Write the proposal: order or skip (with a reason) every candidate, and keep (with a reason) or sell every position. " +
			"Then run: go run ./cmd/trader run -run " + fmt.Sprint(run),
	}
	if c.Signals == nil {
		c.Signals = []Candidate{}
	}
	if preview {
		return c, "", nil
	}
	p := t.RunPath("candidates", date, run)
	t.Event(date, "scan", map[string]any{"run": run, "candidates": len(cands), "filtered": len(filtered)})
	return c, p, writeFile(p, c)
}

// RunResult is trading/results/DATE/run-N.json.
type RunResult struct {
	Date      string     `json:"date"`
	Run       int        `json:"run"`
	Time      time.Time  `json:"time"`
	Proposal  Proposal   `json:"proposal"`
	Decisions []Decision `json:"decisions"`
	LossStop  bool       `json:"loss_stop"`
}

// Run validates run n's proposal and places (on paper) the orders that pass.
// A run's orders are placed once.
func (t *Trader) Run(ctx context.Context, run int) (*RunResult, error) {
	cfg, led, sess, err := t.begin(run)
	if err != nil {
		return nil, err
	}
	date := sess.Date
	resPath := t.RunPath("results", date, run)
	if _, err := os.Stat(resPath); err == nil {
		return nil, fmt.Errorf("run %d of %s was already placed (%s)", run, date, resPath)
	}
	var cands Candidates
	if err := readFile(t.RunPath("candidates", date, run), &cands); err != nil {
		return nil, fmt.Errorf("no candidates for run %d; run scan first: %w", run, err)
	}
	var p Proposal
	if err := readFile(t.RunPath("proposals", date, run), &p); err != nil {
		return nil, fmt.Errorf("reading the proposal: %w", err)
	}
	st, err := led.StateAt(date)
	if err != nil {
		return nil, err
	}
	if err := CheckProposal(p, date, run, cands.Signals, st); err != nil {
		t.Event(date, "proposal_invalid", map[string]any{"run": run, "why": err.Error()})
		return nil, err
	}
	snap, _, err := t.snapshot(ctx, cfg, led, true)
	if err != nil {
		return nil, err
	}
	u, err := market.LoadUniverse(t.UniversePath)
	if err != nil {
		return nil, err
	}
	lim := cfg.Limits()
	scores := Scorecards(st, EnabledStrategies, cfg.Reenabled)
	fresh, filt, _ := ScanSignals(snap, st, lim, scores, u.Symbols, run)
	x := orderCtx{now: snap.Now, date: date, run: run, lim: lim, quotes: snap.Quotes,
		live: map[string]Candidate{}, filtered: map[string]string{}, lossStop: led.LossStopped()}
	for _, c := range fresh {
		x.live[c.ID] = c
	}
	for _, f := range filt {
		x.filtered[SignalID(date, run, f.Strategy, f.Symbol)] = f.Reason
	}
	res := &RunResult{Date: date, Run: run, Time: snap.Now, Proposal: p}
	// Sells first: they never free cash for a same-day buy (T+1), but they
	// do free a strategy slot.
	ordered := append([]Order(nil), p.Orders...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Side == "sell" && ordered[j].Side != "sell" })
	for _, o := range ordered {
		if x.st, err = led.StateAt(date); err != nil {
			return nil, err
		}
		d := Decision{Order: o, Status: "rejected"}
		switch o.Side {
		case "sell":
			if d.Reason = validateSell(o, x); d.Reason == "" {
				lot, _ := x.st.Holding(o.Symbol)
				f := paperSell(lot, snap.Quotes[o.Symbol], spyLast(snap), snap.Now, date, run, "discretionary", o.Reason)
				led.Fills = append(led.Fills, f)
				d.Status, d.Fill = "filled", &f
			}
		case "buy":
			var c Candidate
			if c, d.Reason = validateBuy(o, x); d.Reason == "" {
				f := paperBuy(o, c, snap.Quotes[o.Symbol], spyLast(snap), x)
				if f.Shares <= 0 {
					d.Reason = "rounds to zero shares"
				} else {
					led.Fills = append(led.Fills, f)
					d.Status, d.Fill = "filled", &f
				}
			}
		}
		res.Decisions = append(res.Decisions, d)
		t.Event(date, "decision", map[string]any{"run": run, "decision": d})
	}
	res.LossStop = t.checkLossStop(led, snap)
	if _, err := led.StateAt(date); err != nil {
		return nil, fmt.Errorf("ledger check failed, nothing saved: %w", err)
	}
	if err := led.Save(t.ledgerPath()); err != nil {
		return nil, err
	}
	return res, writeFile(resPath, res)
}

func writeFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func readFile(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
