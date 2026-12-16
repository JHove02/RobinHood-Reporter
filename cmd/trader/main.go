// Command trader runs the paper-trading loop from docs/trading-spec.md.
// Phase 1 is paper only: it reads market data through the guarded MCP client
// and never calls an order tool.
//
//	go run ./cmd/trader scan -run N        sync exits, then write trading/candidates/DATE/run-N.json
//	go run ./cmd/trader scan -preview      show today's signals without acting (any time)
//	go run ./cmd/trader sync -run N        only sell positions whose exit rule fired
//	go run ./cmd/trader run -run N         validate trading/proposals/DATE/run-N.json and place it (paper)
//	go run ./cmd/trader watch              stop-loss check (every 15 minutes, no Claude; see scripts/trader-watch.ps1)
//	go run ./cmd/trader settle [-date D] [-markdown]   after the close: record the day
//	go run ./cmd/trader status             ledger summary (offline)
//	go run ./cmd/trader stop [-reason R]   kill switch: create trading/STOP
//	go run ./cmd/trader resume             user only: clear trading/STOP and the loss stop
//
// Runs are 1, 2 and 3 at the Central times in internal/trade/limits.go. Only
// run 3 buys and applies exit signals and time limits; runs 1 and 2 and
// watch apply stops only. scan, sync and run act only within 20 minutes of
// their run's time and inside the session.
//
// Exit codes: 0 done, 1 error, 2 usage, 3 Robinhood login needed,
// 4 skipped (not a run window, market closed, missed run: do nothing),
// 5 halted (kill switch), 7 proposal invalid (nothing placed; fix and rerun).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/rhauth"
	"github.com/JHove02/robinhood-reporter/internal/rhmcp"
	"github.com/JHove02/robinhood-reporter/internal/trade"
)

func main() { os.Exit(run(os.Args[1:])) }

const usage = "usage: trader <scan|sync|run|watch|settle|status|stop|resume> [flags]"

func run(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	cmd := args[0]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	runN := fs.Int("run", 0, "run number: 1, 2 or 3")
	preview := fs.Bool("preview", false, "scan without acting")
	date := fs.String("date", "", "session date for settle (default today)")
	md := fs.Bool("markdown", false, "settle: print the report section")
	reason := fs.String("reason", "", "stop: why")
	dir := fs.String("dir", "trading", "trading data directory")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	t := &trade.Trader{Dir: *dir, ConfigPath: filepath.Join("config", "trading.local.json"),
		UniversePath: filepath.Join("config", "universe.json"), Log: os.Stderr}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	needRun := func() bool {
		if *runN < 1 || *runN > len(trade.RunTimes) {
			fmt.Fprintln(os.Stderr, "need -run 1, 2 or 3")
			return false
		}
		return true
	}
	withClient := func(f func() error) int {
		c, closeFn, err := connect(ctx)
		if err != nil {
			return fail(err)
		}
		defer closeFn()
		t.C = c
		return fail(f())
	}

	switch cmd {
	case "scan":
		if !*preview && !needRun() {
			return 2
		}
		if *preview && *runN == 0 {
			*runN = 1
		}
		return withClient(func() error {
			c, path, err := t.Scan(ctx, *runN, *preview)
			if err != nil {
				return err
			}
			if path != "" {
				fmt.Println(filepath.ToSlash(path))
			}
			return printScan(c)
		})
	case "sync":
		if !needRun() {
			return 2
		}
		return withClient(func() error {
			r, err := t.Sync(ctx, *runN)
			if err != nil {
				return err
			}
			return printJSON(r)
		})
	case "run":
		if !needRun() {
			return 2
		}
		return withClient(func() error {
			r, err := t.Run(ctx, *runN)
			if err != nil {
				return err
			}
			fmt.Println(filepath.ToSlash(t.RunPath("results", r.Date, r.Run)))
			for _, d := range r.Decisions {
				if d.Status == "filled" {
					fmt.Printf("filled  %s %s $%.2f at %.2f (%.6f shares)\n", d.Order.Side, d.Order.Symbol, d.Fill.Dollars, d.Fill.Price, d.Fill.Shares)
				} else {
					fmt.Printf("rejected %s %s: %s\n", d.Order.Side, d.Order.Symbol, d.Reason)
				}
			}
			if len(r.Decisions) == 0 {
				fmt.Println("no orders: " + r.Proposal.NoTradeReason)
			}
			return nil
		})
	case "watch":
		led, err := trade.LoadLedger(filepath.Join(*dir, "ledger.json"))
		if err != nil {
			return fail(err)
		}
		lots, err := trade.Watching(led, trade.SessionFor(time.Now()).Date)
		if err != nil {
			return fail(err)
		}
		if len(lots) == 0 {
			fmt.Println("nothing to watch")
			return 0
		}
		return withClient(func() error {
			r, err := t.Watch(ctx)
			if err != nil {
				return err
			}
			for _, f := range r.Sold {
				fmt.Printf("sold %s at %.2f: %s\n", f.Symbol, f.Price, f.Why)
			}
			for _, d := range r.Deferred {
				fmt.Println("deferred", d)
			}
			if r.LossStop {
				fmt.Println("loss stop is on")
			}
			fmt.Printf("checked %d positions\n", r.Checked)
			return nil
		})
	case "settle":
		return withClient(func() error {
			d, err := t.Settle(ctx, *date)
			if err != nil {
				return err
			}
			if *md {
				fmt.Print(d.Markdown())
				return nil
			}
			fmt.Println(filepath.ToSlash(filepath.Join(*dir, "daily", d.Date+".json")))
			return nil
		})
	case "status":
		return fail(status(t))
	case "stop":
		msg := time.Now().Format(time.RFC3339) + " " + strings.TrimSpace(*reason)
		if err := os.MkdirAll(*dir, 0o755); err != nil {
			return fail(err)
		}
		if err := os.WriteFile(filepath.Join(*dir, "STOP"), []byte(msg+"\n"), 0o644); err != nil {
			return fail(err)
		}
		fmt.Println("kill switch on: trading/STOP created; no orders until the user runs resume")
		return 0
	case "resume":
		return fail(resume(t))
	}
	fmt.Fprintln(os.Stderr, usage)
	return 2
}

func printScan(c *trade.Candidates) error {
	a := c.Account
	fmt.Printf("%s run %d  market open: %v  market filter (SPY %.2f vs 200-day %.2f): %v\n",
		c.Date, c.Run, c.MarketOpen, c.SPY, c.SPYSMA200, c.MarketOK)
	fmt.Printf("equity $%.2f  settled $%.2f  settling $%.2f  invested $%.2f  buys left %d  loss stop %v\n",
		a.Equity, a.Settled, a.Unsettled, a.Deployed, a.BuysLeft, a.LossStop)
	if c.Sync != nil {
		for _, f := range c.Sync.Sold {
			fmt.Printf("sold    %s at %.2f: %s (%s)\n", f.Symbol, f.Price, f.Reason, f.Why)
		}
		for _, d := range c.Sync.Deferred {
			fmt.Println("deferred", d)
		}
	}
	for _, p := range c.Positions {
		fmt.Printf("holding %-6s %-9s since %s  %+.2f%%  %s\n", p.Symbol, p.Strategy, p.EntryDate, p.Return*100, p.Exit)
	}
	for _, s := range c.Signals {
		fmt.Printf("signal  %-34s ask %.2f  stop %.2f  %s\n", s.ID, s.Ask, s.Stop, s.Why)
	}
	for _, f := range c.Filtered {
		fmt.Printf("filtered %s %s: %s\n", f.Strategy, f.Symbol, f.Reason)
	}
	for _, n := range c.Notes {
		fmt.Println("note:", n)
	}
	if len(c.Signals) == 0 {
		fmt.Println("no candidates")
	}
	return nil
}

func status(t *trade.Trader) error {
	cfg, err := trade.LoadConfig(t.ConfigPath)
	if err != nil {
		return err
	}
	led, err := trade.LoadLedger(filepath.Join(t.Dir, "ledger.json"))
	if err != nil {
		return err
	}
	today := trade.SessionFor(time.Now()).Date
	st, err := led.StateAt(today)
	if err != nil {
		return fmt.Errorf("ledger check failed: %w", err)
	}
	stop, why := t.Stopped(cfg)
	lim := cfg.Limits()
	fmt.Printf("phase %d (paper)  kill switch: %v %s  loss stop: %v\n", cfg.Phase, stop, why, led.LossStopped())
	fmt.Printf("limits: $%.0f total, $%.0f-$%.0f per order, %d buys a day; strategies %s\n",
		lim.TotalMax, lim.OrderMin, lim.OrderMax, lim.BuysPerDay, strings.Join(lim.Strategies, ", "))
	fmt.Printf("cash: $%.2f settled, $%.2f settling; invested $%.2f (at cost) in %d positions; %d fills\n",
		st.Settled, st.Unsettled, st.Deployed(), len(st.Open), len(led.Fills))
	for _, l := range st.Open {
		fmt.Printf("  %-6s %-9s since %s  $%.2f  stop %.2f\n", l.Symbol, l.Strategy, l.EntryDate, l.Cost, l.Stop)
	}
	for _, s := range trade.Scorecards(st, trade.EnabledStrategies, cfg.Reenabled) {
		fmt.Printf("  %-9s %d closed, expectancy %+.2f%%, P&L $%+.2f, open %d, off %v\n", s.Strategy, s.Trades, s.Expect*100, s.PnL, s.Open, s.Off)
	}
	return nil
}

// resume is for the user only: it clears the kill switch and the loss stop.
func resume(t *trade.Trader) error {
	led, err := trade.LoadLedger(filepath.Join(t.Dir, "ledger.json"))
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(t.Dir, "STOP")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if led.LossStopped() {
		now := time.Now()
		led.Events = append(led.Events, trade.Event{Time: now, Date: trade.SessionFor(now).Date, Kind: "resume", Note: "user resumed"})
		if err := led.Save(filepath.Join(t.Dir, "ledger.json")); err != nil {
			return err
		}
	}
	fmt.Println("resumed: kill switch and loss stop cleared")
	return nil
}

func printJSON(v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

func connect(ctx context.Context) (*rhmcp.Client, func(), error) {
	store, err := rhauth.DefaultStore()
	if err != nil {
		return nil, nil, err
	}
	h, err := rhauth.NewHandler(store, rhauth.Unattended)
	if err != nil {
		return nil, nil, err
	}
	c, err := rhmcp.Connect(ctx, h)
	if err != nil {
		return nil, nil, err
	}
	return c, func() { c.Close() }, nil
}

func fail(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, rhauth.ErrLoginRequired):
		fmt.Fprintln(os.Stderr, "error:", err)
		return 3
	case errors.Is(err, trade.ErrSkip):
		fmt.Fprintln(os.Stderr, err)
		return 4
	case errors.Is(err, trade.ErrHalted):
		fmt.Fprintln(os.Stderr, err)
		return 5
	case errors.Is(err, trade.ErrInvalid):
		fmt.Fprintln(os.Stderr, err)
		return 7
	}
	fmt.Fprintln(os.Stderr, "error:", err)
	return 1
}
