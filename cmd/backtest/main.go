// Command backtest runs the backtest gate from docs/strategies.md.
//
//	go run ./cmd/backtest [-strategy all|dip|breakout|momentum|pead] [-from 2010-01-01] [-to DATE]
//	                      [-refresh] [-offline] [-markdown] [-trades]
//
// Data (split-adjusted daily bars for config/universe.json plus
// SPY, and earnings history) is fetched through the guarded MCP client with
// market-data tools only, and cached in trading/cache (12 hours; -refresh
// refetches). Results are printed and saved to trading/backtests/.
//
// Exit codes: 0 every strategy run passed the gate, 1 error, 2 usage,
// 3 Robinhood login needed, 6 at least one strategy failed the gate.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/backtest"
	"github.com/JHove02/robinhood-reporter/internal/market"
	"github.com/JHove02/robinhood-reporter/internal/rhauth"
	"github.com/JHove02/robinhood-reporter/internal/rhmcp"
	"github.com/JHove02/robinhood-reporter/internal/strategy"
)

// warmup is how much history before -from the indicators need (200-day SMA
// plus the 126-session momentum lookback, with margin).
const warmup = -400

func main() {
	os.Exit(run())
}

func run() int {
	name := flag.String("strategy", "all", "strategy name or all")
	from := flag.String("from", "2010-01-01", "first session to trade")
	to := flag.String("to", "", "last session (default: latest)")
	refresh := flag.Bool("refresh", false, "refetch all market data")
	offline := flag.Bool("offline", false, "use cached data only")
	md := flag.Bool("markdown", false, "also print a Markdown block for docs/strategies.md")
	showTrades := flag.Bool("trades", false, "save every trade to the result file")
	universePath := flag.String("universe", "config/universe.json", "universe file")
	cacheDir := flag.String("cache", "trading/cache", "market data cache")
	outDir := flag.String("out", "trading/backtests", "results directory")
	flag.Parse()

	var strats []strategy.Strategy
	if *name == "all" {
		strats = strategy.All()
	} else {
		s, err := strategy.ByName(*name)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		strats = []strategy.Strategy{s}
	}

	u, err := market.LoadUniverse(*universePath)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	store := market.NewStore(*cacheDir, nil)
	store.Refresh = *refresh
	store.Log = func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }
	if !*offline {
		c, closeFn, err := connect(ctx)
		if err != nil {
			return fail(err)
		}
		defer closeFn()
		store.C = c
	}

	start, err := time.Parse("2006-01-02", *from)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bad -from:", err)
		return 2
	}
	fetchFrom := start.AddDate(0, 0, warmup*7/5).Format("2006-01-02")
	syms := append([]string{strategy.Benchmark}, u.Symbols...)
	bars, err := store.Bars(ctx, syms, fetchFrom)
	if err != nil {
		return fail(err)
	}
	if bad := market.Validate(bars); len(bad) > 0 {
		return fail(fmt.Errorf("bad price data, refusing to backtest: %s", strings.Join(bad, "; ")))
	}
	if _, ok := bars[strategy.Benchmark]; !ok {
		return fail(errors.New("no benchmark (SPY) bars"))
	}
	var missing []string
	for _, s := range u.Symbols {
		if _, ok := bars[s]; !ok {
			missing = append(missing, s)
		}
	}
	if len(missing) > 0 {
		fmt.Fprintf(os.Stderr, "note: no price data for %s; left out\n", strings.Join(missing, ", "))
	}
	var earnings map[string][]market.Earnings
	for _, s := range strats {
		if _, ok := s.(strategy.Starter); ok {
			if earnings, err = store.Earnings(ctx, u.Symbols); err != nil {
				return fail(err)
			}
			break
		}
	}
	v := strategy.NewView(bars, earnings)

	cfg := backtest.Defaults()
	cfg.From, cfg.To = *from, *to
	asOf := time.Now().Format("2006-01-02")
	version := gitVersion()
	code := 0
	for _, s := range strats {
		r, err := backtest.Run(s, v, cfg)
		if err != nil {
			return fail(err)
		}
		fmt.Print(r.Text())
		if *md {
			fmt.Println()
			fmt.Print(r.Markdown(asOf, version))
		}
		fmt.Println()
		if err := save(*outDir, asOf, version, u, r, *showTrades); err != nil {
			return fail(err)
		}
		if !r.Gate.Pass {
			code = 6
		}
	}
	return code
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

func save(dir, asOf, version string, u *market.Universe, r *backtest.Result, trades bool) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	out := map[string]any{
		"as_of": asOf, "code_version": version,
		"universe": map[string]string{"index": u.Index, "as_of": u.AsOf},
		"result":   r,
	}
	if trades {
		out["trades"] = r.Trades
		out["sleeve_trades"] = r.Sleeve.Trades
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%s.json", r.Strategy, asOf)), b, 0o644)
}

func gitVersion() string {
	out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return "unknown"
	}
	v := strings.TrimSpace(string(out))
	if st, err := exec.Command("git", "status", "--porcelain", "--", "internal/strategy", "internal/backtest").Output(); err == nil && len(st) > 0 {
		v += "+dirty"
	}
	return v
}

func fail(err error) int {
	fmt.Fprintln(os.Stderr, "error:", err)
	if errors.Is(err, rhauth.ErrLoginRequired) {
		return 3
	}
	return 1
}
