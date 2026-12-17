package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/market"
	"github.com/JHove02/robinhood-reporter/internal/report"
	"github.com/JHove02/robinhood-reporter/internal/rhauth"
	"github.com/JHove02/robinhood-reporter/internal/trade"
)

// Bot runs the schedule. Paths are relative to the repo root (the working
// directory).
type Bot struct {
	Now     func() time.Time
	Connect func(ctx context.Context) (market.Caller, func(), error)
	Claude  Claude
	Notify  func(title, msg string)
	Logf    func(format string, a ...any)

	TradingDir string // trading
	ReportsDir string // reports
	ConfigDir  string // config

	mu      sync.Mutex // guards state and alerted
	st      state
	alerted map[string]bool
	report  sync.Mutex // one report job at a time
}

func (b *Bot) trader(c market.Caller) *trade.Trader {
	return &trade.Trader{Dir: b.TradingDir, ConfigPath: filepath.Join(b.ConfigDir, "trading.local.json"),
		UniversePath: filepath.Join(b.ConfigDir, "universe.json"), C: c, Now: b.Now}
}

func (b *Bot) statePath() string { return filepath.Join(b.TradingDir, "bot-state.json") }

// connectWaits are the pauses between connection attempts (about 6 minutes
// in all). Right after the PC wakes from sleep, Wi-Fi and DNS can take a
// minute or two to come back, and a job that is due fires at once.
var connectWaits = []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 2 * time.Minute}

// connect is Connect with retries. A login problem is not retried: only a
// person can fix it.
func (b *Bot) connect(ctx context.Context) (market.Caller, func(), error) {
	for i := 0; ; i++ {
		c, closeFn, err := b.Connect(ctx)
		if err == nil || errors.Is(err, rhauth.ErrLoginRequired) || i == len(connectWaits) {
			return c, closeFn, err
		}
		b.Logf("connect failed (try %d), retrying in %s: %v", i+1, connectWaits[i], err)
		select {
		case <-ctx.Done():
			return nil, nil, err
		case <-time.After(connectWaits[i]):
		}
	}
}

// alert notifies once per day per key, so a problem every 15 minutes doesn't
// become a notification every 15 minutes.
func (b *Bot) alert(key, title, msg string) {
	day := b.Now().In(trade.Central).Format("2006-01-02")
	b.mu.Lock()
	if b.alerted == nil {
		b.alerted = map[string]bool{}
	}
	seen := b.alerted[day+key]
	b.alerted[day+key] = true
	b.mu.Unlock()
	b.Logf("ALERT %s: %s", title, msg)
	if !seen {
		b.Notify(title, msg)
	}
}

// problem logs a job error and alerts for the ones a person must act on.
func (b *Bot) problem(job string, err error) {
	switch {
	case errors.Is(err, trade.ErrSkip):
		b.Logf("%s: %v", job, err)
	case errors.Is(err, rhauth.ErrLoginRequired):
		b.alert("login", "Robinhood login needed", "Run: go run ./cmd/reporter login")
	case errors.Is(err, trade.ErrHalted):
		b.alert("halted", "Trading halted", err.Error())
	default:
		b.alert(job, "Bot job failed: "+job, err.Error())
	}
}

// Tick runs every slot that is due now. Trade runs and stop checks run in
// order on the caller's goroutine (they share the ledger); the report runs
// in the background because it can take many minutes.
func (b *Bot) Tick(ctx context.Context) {
	now := b.Now()
	b.mu.Lock()
	b.st = loadState(b.statePath(), now.In(trade.Central).Format("2006-01-02"))
	due := Due(now, b.st.Done)
	for _, s := range due {
		b.st.Done[s.Key] = true // marked first: a failed job is not retried
	}
	if len(due) > 0 {
		if err := b.st.save(b.statePath()); err != nil {
			b.Logf("saving state: %v", err)
		}
	}
	b.mu.Unlock()
	for _, s := range due {
		switch s.Kind {
		case KindTrade:
			b.TradeRun(ctx, s.Run)
		case KindWatch:
			b.Watch(ctx)
		case KindReport:
			go b.Report(ctx)
		}
	}
}

// Watch is the stop-loss check. With nothing held it doesn't connect.
func (b *Bot) Watch(ctx context.Context) {
	tr := b.trader(nil)
	led, err := trade.LoadLedger(filepath.Join(b.TradingDir, "ledger.json"))
	if err != nil {
		b.problem("watch", err)
		return
	}
	lots, err := trade.Watching(led, trade.SessionFor(b.Now()).Date)
	if err != nil || len(lots) == 0 {
		if err != nil {
			b.problem("watch", err)
		}
		return
	}
	c, closeFn, err := b.connect(ctx)
	if err != nil {
		b.problem("watch", err)
		return
	}
	defer closeFn()
	tr.C = c
	r, err := tr.Watch(ctx)
	if err != nil {
		b.problem("watch", err)
		return
	}
	b.Logf("watch: checked %d positions", r.Checked)
	for _, f := range r.Sold {
		b.Logf("watch: sold %s at %.2f (%s)", f.Symbol, f.Price, f.Why)
		b.Notify("Paper stop-loss sold", fmt.Sprintf("%s at %.2f: %s", f.Symbol, f.Price, f.Why))
	}
	for _, d := range r.Deferred {
		b.Logf("watch: %s", d)
	}
}

// TradeRun syncs and scans run n in-process. When there is nothing to decide
// (no candidates and no positions) it records a no-trade proposal itself;
// otherwise Claude decides with /trade-run, using the candidates just written.
func (b *Bot) TradeRun(ctx context.Context, n int) {
	job := fmt.Sprintf("trade-run-%d", n)
	c, closeFn, err := b.connect(ctx)
	if err != nil {
		b.problem(job, err)
		return
	}
	tr := b.trader(c)
	cands, path, err := tr.Scan(ctx, n, false)
	if err != nil {
		closeFn()
		b.problem(job, err)
		return
	}
	if cands.Sync != nil {
		for _, f := range cands.Sync.Sold {
			b.Notify("Paper trade", fmt.Sprintf("sold %s at %.2f: %s", f.Symbol, f.Price, f.Reason))
		}
	}
	b.Logf("%s: %d candidates, %d positions (%s)", job, len(cands.Signals), len(cands.Positions), filepath.ToSlash(path))
	if len(cands.Signals) > 0 || len(cands.Positions) > 0 {
		closeFn()
		if err := b.Claude.Run(ctx, job, fmt.Sprintf("/trade-run %d", n), TradeTools, "low"); err != nil {
			b.problem(job, err)
		}
		return
	}
	defer closeFn()
	p := trade.Proposal{Date: cands.Date, Run: n, Orders: []trade.Order{}, Skipped: []trade.Skip{}, Holds: []trade.Hold{},
		NoTradeReason: noTradeReason(cands)}
	if err := writeJSON(cands.ProposalTo, p); err != nil {
		b.problem(job, err)
		return
	}
	if _, err := tr.Run(ctx, n); err != nil {
		b.problem(job, err)
		return
	}
	b.Logf("%s: no trade (%s), recorded without Claude", job, p.NoTradeReason)
}

func noTradeReason(c *trade.Candidates) string {
	switch {
	case !c.MarketOK:
		return fmt.Sprintf("market filter off: SPY %.2f is below its 200-day average %.2f; no positions to review", c.SPY, c.SPYSMA200)
	case c.Run != trade.BuyRun:
		return fmt.Sprintf("review run with no positions; buys happen at run %d", trade.BuyRun)
	case len(c.Filtered) > 0:
		return fmt.Sprintf("no buyable signals (%d blocked by a rule) and no positions", len(c.Filtered))
	}
	return "no signals and no positions"
}

// Report writes any missing daily reports with /daily-report, then applies
// the retention rule. With nothing missing it doesn't start Claude.
func (b *Bot) Report(ctx context.Context) {
	if !b.report.TryLock() {
		return
	}
	defer b.report.Unlock()
	c, closeFn, err := b.connect(ctx)
	if err != nil {
		b.problem("report", err)
		return
	}
	_, sessions, err := report.NewFetcher(c).Sessions(ctx)
	closeFn()
	if err != nil {
		b.problem("report", err)
		return
	}
	finished := func(d string) bool { return report.Finished(b.ReportsDir, d) }
	missing := report.Missing(sessions, finished, 3)
	if len(missing) > 0 {
		b.Logf("report: writing %s", strings.Join(missing, ", "))
		if err := b.Claude.Run(ctx, "daily-report", "/daily-report", ReportTools, ""); err != nil {
			b.problem("report", err)
		}
		for _, d := range missing {
			if !finished(d) {
				b.alert("report-"+d, "Report not finished", "reports/"+d+".md still has placeholders; see trading/log/claude")
			}
		}
	}
	removed, err := report.Cleanup(b.ReportsDir, b.Now(), false)
	if err != nil {
		b.problem("cleanup", err)
	} else if len(removed) > 0 {
		b.Logf("cleanup: removed %s", strings.Join(removed, ", "))
	}
}

// Run starts with a health check and a report catch-up, then ticks every
// 20 seconds until ctx is done.
func (b *Bot) Run(ctx context.Context) {
	if _, closeFn, err := b.connect(ctx); err != nil {
		b.problem("health", err)
	} else {
		closeFn()
		b.Logf("Robinhood connection ok")
	}
	go b.Report(ctx)
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		b.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func writeJSON(path string, v any) error {
	bs, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(bs, '\n'), 0o644)
}
