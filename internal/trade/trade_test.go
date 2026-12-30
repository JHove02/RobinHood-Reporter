package trade

import (
	"context"
	"errors"
	"fmt"
	"github.com/JHove02/robinhood-reporter/internal/trade/tradetest"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeMarket = tradetest.Market

func at(date string, hh, mm int) time.Time { return tradetest.At(date, hh, mm) }

// newWorld is tradetest.NewWorld with a Trader on it.
func newWorld(t *testing.T) (*Trader, *fakeMarket) {
	dir := t.TempDir()
	f, u := tradetest.NewWorld(t, dir, false)
	tr := &Trader{Dir: filepath.Join(dir, "trading"), ConfigPath: filepath.Join(dir, "trading.local.json"),
		UniversePath: u, C: f, Now: func() time.Time { return f.Now }}
	return tr, f
}

func writeProposal(t *testing.T, tr *Trader, p Proposal) {
	t.Helper()
	if err := writeFile(tr.RunPath("proposals", p.Date, p.Run), p); err != nil {
		t.Fatal(err)
	}
}

// runAt is 5 minutes after run n's scheduled time on date.
func runAt(date string, n int) time.Time {
	at, _ := ScheduledRun(mustDate(date), n)
	return at.Add(5 * time.Minute)
}

func TestPaperDay(t *testing.T) {
	tr, f := newWorld(t)
	ctx := context.Background()

	// Run 1 lists the signal but can't buy: buys happen at BuyRun.
	f.Now = runAt("2026-12-16", 1)
	c1, _, err := tr.Scan(ctx, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(c1.Signals) != 0 || len(c1.Filtered) != 1 || !strings.Contains(c1.Filtered[0].Reason, "only at run 3") {
		t.Fatalf("run 1: candidates %+v, filtered %+v", c1.Signals, c1.Filtered)
	}

	f.Now = runAt("2026-12-16", BuyRun)
	c, _, err := tr.Scan(ctx, BuyRun, false)
	if err != nil {
		t.Fatal(err)
	}
	if !c.MarketOpen || !c.MarketOK {
		t.Fatalf("market open %v, filter %v", c.MarketOpen, c.MarketOK)
	}
	if len(c.Signals) != 1 || c.Signals[0].Strategy != "dip" || c.Signals[0].Symbol != "AAA" {
		t.Fatalf("candidates = %+v, filtered = %+v", c.Signals, c.Filtered)
	}
	id := c.Signals[0].ID

	// An incomplete proposal is rejected whole.
	writeProposal(t, tr, Proposal{Date: "2026-12-16", Run: BuyRun, NoTradeReason: "x"})
	if _, err := tr.Run(ctx, BuyRun); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "neither ordered nor skipped") {
		t.Fatalf("want invalid proposal, got %v", err)
	}

	writeProposal(t, tr, Proposal{Date: "2026-12-16", Run: BuyRun, Orders: []Order{
		{Symbol: "AAA", Side: "buy", Dollars: 20, Strategy: "dip", SignalID: id, Thesis: "only candidate"},
	}})
	r, err := tr.Run(ctx, BuyRun)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Decisions) != 1 || r.Decisions[0].Status != "filled" {
		t.Fatalf("decisions = %+v", r.Decisions)
	}
	fill := r.Decisions[0].Fill
	if fill.Price <= f.Live["AAA"] || fill.Shares != floorTo(20/fill.Price, 6) || fill.Stop <= 0 || fill.MaxDays != 10 {
		t.Fatalf("buy fill = %+v (want ask price, 6-decimal shares, stop, 10 days)", fill)
	}
	if _, err := tr.Run(ctx, BuyRun); err == nil || !strings.Contains(err.Error(), "already placed") {
		t.Fatalf("second run: %v", err)
	}

	// Thursday: AAA bounces above its 5-day average. Run 1 doesn't sell (the
	// exit signal is judged near the close); run 3 sells at the bid.
	f.NextDay("2026-12-17", map[string]float64{"AAA": f.Live["AAA"] * 1.08, "SPY": f.Live["SPY"] * 1.005})
	f.Now = runAt("2026-12-17", 1)
	c2, _, err := tr.Scan(ctx, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(c2.Sync.Sold) != 0 || len(c2.Positions) != 1 {
		t.Fatalf("run 1 sold %+v", c2.Sync.Sold)
	}
	f.Now = runAt("2026-12-17", BuyRun)
	c3, _, err := tr.Scan(ctx, BuyRun, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(c3.Sync.Sold) != 1 || c3.Sync.Sold[0].Reason != "signal" {
		t.Fatalf("Thursday sync = %+v", c3.Sync)
	}
	sold := c3.Sync.Sold[0]
	if sold.Price >= f.Live["AAA"] || sold.Shares != fill.Shares {
		t.Fatalf("sell fill = %+v (want the bid, whole lot)", sold)
	}
	if len(c3.Signals) != 0 {
		t.Fatalf("AAA was sold today; it can't be a candidate: %+v", c3.Signals)
	}
	led, _ := LoadLedger(tr.ledgerPath())
	thu, _ := led.StateAt("2026-12-17")
	fri, _ := led.StateAt("2026-12-18")
	if math.Abs(thu.Unsettled-sold.Dollars) > 1e-9 || math.Abs(fri.Settled-(80+sold.Dollars)) > 1e-9 {
		t.Fatalf("settlement: Thursday %+v, Friday %+v", thu, fri)
	}
	if len(fri.Closed) != 1 || fri.Closed[0].PnL <= 0 || fri.Closed[0].SPYReturn == 0 {
		t.Fatalf("closed = %+v", fri.Closed)
	}

	// Only market-data tools were used.
	for _, c := range f.Calls {
		if !strings.HasPrefix(c, "get_") {
			t.Fatalf("called %s", c)
		}
	}

	// Settle after the close writes the day's record.
	f.Now = at("2026-12-17", 15, 30)
	d, err := tr.Settle(ctx, "2026-12-17")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Fills) != 1 || !strings.Contains(d.Markdown(), "| 3 | sell | AAA | dip |") {
		t.Fatalf("daily = %+v\n%s", d, d.Markdown())
	}
}

func TestWatchStop(t *testing.T) {
	tr, f := newWorld(t)
	ctx := context.Background()

	// Nothing held: watch makes no Robinhood call.
	f.Now = at("2026-12-16", 10, 0)
	if r, err := tr.Watch(ctx); err != nil || r.Checked != 0 || len(f.Calls) != 0 {
		t.Fatalf("empty watch: %+v %v, calls %v", r, err, f.Calls)
	}

	f.Now = runAt("2026-12-16", BuyRun)
	c, _, err := tr.Scan(ctx, BuyRun, false)
	if err != nil || len(c.Signals) != 1 {
		t.Fatalf("scan: %v %+v", err, c)
	}
	writeProposal(t, tr, Proposal{Date: "2026-12-16", Run: BuyRun, Orders: []Order{
		{Symbol: "AAA", Side: "buy", Dollars: 25, Strategy: "dip", SignalID: c.Signals[0].ID, Thesis: "test"},
	}})
	r, err := tr.Run(ctx, BuyRun)
	if err != nil || r.Decisions[0].Status != "filled" {
		t.Fatalf("buy: %v %+v", err, r)
	}
	stop := r.Decisions[0].Fill.Stop

	// Same day: never sold, even below the stop.
	f.Now = at("2026-12-16", 14, 40)
	f.Live["AAA"] = stop * 0.9
	if r, err := tr.Watch(ctx); err != nil || r.Checked != 0 {
		t.Fatalf("same-day watch: %+v %v", r, err)
	}

	// Next morning above the stop: kept. Then it falls through: sold at the bid.
	f.NextDay("2026-12-17", map[string]float64{"AAA": stop * 1.02})
	f.Now = at("2026-12-17", 9, 0)
	if r, err := tr.Watch(ctx); err != nil || len(r.Sold) != 0 || r.Checked != 1 {
		t.Fatalf("above stop: %+v %v", r, err)
	}
	f.Now = at("2026-12-17", 10, 15)
	f.Live["AAA"] = stop * 0.99
	w, err := tr.Watch(ctx)
	if err != nil || len(w.Sold) != 1 || w.Sold[0].Reason != "stop" || w.Sold[0].Run != WatchRun || w.Sold[0].Price >= f.Live["AAA"] {
		t.Fatalf("stop watch: %+v %v", w, err)
	}

	// Outside the session (first 15 minutes): skipped.
	f.Now = at("2026-12-17", 8, 40)
	if _, err := tr.Watch(ctx); !errors.Is(err, ErrSkip) {
		t.Fatalf("early watch: %v", err)
	}
}

func TestRunChecks(t *testing.T) {
	tr, f := newWorld(t)
	ctx := context.Background()

	f.Now = runAt("2026-12-16", 1).Add(20 * time.Minute) // 25 minutes late
	if _, _, err := tr.Scan(ctx, 1, false); !errors.Is(err, ErrSkip) {
		t.Fatalf("late run: %v", err)
	}
	f.Now = runAt("2026-12-16", BuyRun)
	if err := os.MkdirAll(tr.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(tr.Dir, "STOP"), []byte("test"), 0o644)
	if _, _, err := tr.Scan(ctx, BuyRun, false); !errors.Is(err, ErrHalted) {
		t.Fatalf("kill switch: %v", err)
	}
	os.Remove(filepath.Join(tr.Dir, "STOP"))

	f.Report = map[string]string{"AAA": "2026-12-18"}
	c, _, err := tr.Scan(ctx, BuyRun, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Signals) != 0 || len(c.Filtered) != 1 || !strings.Contains(c.Filtered[0].Reason, "earnings") {
		t.Fatalf("earnings blackout: %+v %+v", c.Signals, c.Filtered)
	}
	f.Report = nil

	f.Now = runAt("2026-12-16", BuyRun).Add(time.Minute)
	f.Spread = 0.01
	c, _, err = tr.Scan(ctx, BuyRun, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Signals) != 0 || !strings.Contains(c.Filtered[0].Reason, "spread") {
		t.Fatalf("wide spread: %+v", c.Filtered)
	}
}

func TestValidateBuyLimits(t *testing.T) {
	now := at("2026-12-16", 9, 20)
	q := Quote{Symbol: "AAA", Bid: 99.98, Ask: 100.02, State: "active", BidTime: now, AskTime: now}
	cand := Candidate{ID: "sig"}
	base := func() orderCtx {
		return orderCtx{now: now, date: "2026-12-16", run: BuyRun, lim: Config{}.Limits(),
			st:   State{Settled: 100, SoldToday: map[string]bool{}},
			live: map[string]Candidate{"sig": cand}, quotes: map[string]Quote{"AAA": q}}
	}
	buy := Order{Symbol: "AAA", Side: "buy", Dollars: 20, Strategy: "dip", SignalID: "sig"}
	if _, why := validateBuy(buy, base()); why != "" {
		t.Fatalf("valid buy rejected: %s", why)
	}
	cases := []struct {
		name string
		mod  func(*Order, *orderCtx)
		want string
	}{
		{"over order max", func(o *Order, x *orderCtx) { o.Dollars = 25.01 }, "per-order"},
		{"under min", func(o *Order, x *orderCtx) { o.Dollars = 0.5 }, "minimum"},
		{"fractions of a cent", func(o *Order, x *orderCtx) { o.Dollars = 10.001 }, "decimals"},
		{"signal gone", func(o *Order, x *orderCtx) { x.live = nil }, "no longer fires"},
		{"loss stop", func(o *Order, x *orderCtx) { x.lossStop = true }, "loss stop"},
		{"buys per day", func(o *Order, x *orderCtx) { x.st.BuysToday = make([]Fill, 3) }, "daily buy limit"},
		{"total", func(o *Order, x *orderCtx) {
			x.st.Open = []Lot{{Symbol: "X", Cost: 25}, {Symbol: "Y", Cost: 25}, {Symbol: "Z", Cost: 25}, {Symbol: "W", Cost: 15}}
		}, "over the $100.00 total"},
		{"settled cash", func(o *Order, x *orderCtx) { x.st.Settled = 10; x.st.Unsettled = 50 }, "settled cash"},
		{"strategy full", func(o *Order, x *orderCtx) {
			x.st.Open = []Lot{{Symbol: "X", Strategy: "dip", Cost: 5}, {Symbol: "Y", Strategy: "dip", Cost: 5}}
		}, "already holds 2"},
		{"sold today", func(o *Order, x *orderCtx) { x.st.SoldToday["AAA"] = true }, "same-day"},
		{"stale quote", func(o *Order, x *orderCtx) { x.now = now.Add(2 * time.Minute) }, "old"},
		{"not the buy run", func(o *Order, x *orderCtx) { x.run = 1 }, "only at run 3"},
	}
	for _, c := range cases {
		o, x := buy, base()
		c.mod(&o, &x)
		if _, why := validateBuy(o, x); !strings.Contains(why, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, why, c.want)
		}
	}
}

func TestConfigOnlyLowers(t *testing.T) {
	l := Config{OrderMax: 50, TotalMax: 60, BuysPerDay: 9, Strategies: []string{"dip", "pead"}}.Limits()
	if l.OrderMax != OrderMax || l.TotalMax != 60 || l.BuysPerDay != BuysPerDay || len(l.Strategies) != 1 {
		t.Fatalf("limits = %+v", l)
	}
}

func TestClock(t *testing.T) {
	if !EarlyClose(time.Date(2026, 11, 27, 12, 0, 0, 0, Eastern)) || !EarlyClose(time.Date(2026, 12, 24, 12, 0, 0, 0, Eastern)) {
		t.Fatal("2026-11-27 and 2026-12-24 close early")
	}
	if EarlyClose(time.Date(2027, 12, 24, 12, 0, 0, 0, Eastern)) {
		t.Fatal("2027-12-24 is a Friday: closed, not early")
	}
	half := SessionFor(at("2026-12-24", 11, 50))
	if err := CheckWindow(at("2026-12-24", 11, 50), 2, half); err == nil {
		t.Fatal("run 2 must not act on an early-close day")
	}
	if err := CheckWindow(at("2026-12-24", 9, 20), 1, half); err != nil {
		t.Fatalf("run 1 on an early-close day: %v", err)
	}
	late := runAt("2026-12-16", 2).Add(16 * time.Minute)
	if err := CheckWindow(late, 2, SessionFor(late)); err == nil {
		t.Fatal("run 2 more than 20 minutes late must be missed")
	}
}

func TestScorecardSwitchOff(t *testing.T) {
	st := State{}
	for i := 0; i < SwitchOffTrades; i++ {
		st.Closed = append(st.Closed, Trade{Lot: Lot{Strategy: "dip"}, ExitDate: fmt.Sprintf("2027-01-%02d", i+1), Return: -0.01})
	}
	if sc := Scorecards(st, []string{"dip"}, nil); !sc[0].Off {
		t.Fatal("20 losing trades must switch the strategy off")
	}
	if sc := Scorecards(st, []string{"dip"}, map[string]string{"dip": "2027-01-10"}); sc[0].Off || sc[0].Trades != 10 {
		t.Fatalf("reenabled: %+v", sc[0])
	}
}

func TestLedgerRejectsBadFills(t *testing.T) {
	l := &Ledger{StartingCash: 100, Fills: []Fill{{ID: "s", Date: "2026-12-16", Symbol: "AAA", Side: "sell", Shares: 1, Dollars: 10}}}
	if _, err := l.StateAt("2026-12-16"); err == nil {
		t.Fatal("a sell with no lot must fail the ledger check")
	}
	l.Fills = []Fill{{ID: "b", Date: "2026-12-16", Symbol: "AAA", Side: "buy", Shares: 1, Dollars: 150}}
	if _, err := l.StateAt("2026-12-16"); err == nil {
		t.Fatal("negative cash must fail the ledger check")
	}
}

// TestNoOrderTools: phase 1 is paper only. The trade package must not name
// any Robinhood tool that places, reviews, cancels or approves an order.
func TestNoOrderTools(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	bad := []string{"place_", "review_", "cancel_", "decline_", "exercise_", "preview_crypto"}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range bad {
			if strings.Contains(string(b), w) {
				t.Errorf("%s mentions %q: order tools are not allowed in phase 1", f, w)
			}
		}
	}
}

func TestParseFractional(t *testing.T) {
	// Shape recorded from get_equity_tradability on 2026-12-15.
	raw := []byte(`{"data":{"results":[
		{"account_type_tradabilities":[{"account_type":"individual","account_type_tradability":"tradable"}],"fractional_tradability":"tradable","state":"active","symbol":"AAA","tradeable":true},
		{"account_type_tradabilities":[{"account_type":"individual","account_type_tradability":"tradable"}],"fractional_tradability":"untradable","state":"active","symbol":"BBB","tradeable":true},
		{"account_type_tradabilities":[{"account_type":"individual","account_type_tradability":"untradable"}],"fractional_tradability":"tradable","state":"active","symbol":"CCC","tradeable":true},
		{"account_type_tradabilities":[],"fractional_tradability":"tradable","state":"inactive","symbol":"DDD","tradeable":true}]}}`)
	got, err := parseFractional(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !got["AAA"] || got["BBB"] || got["CCC"] || got["DDD"] {
		t.Fatalf("fractional = %v", got)
	}
}
