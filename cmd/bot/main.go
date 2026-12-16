// Command bot is the one command that runs everything: the dashboard, the
// paper trader's runs and stop-loss watch, and the daily report. Leave it
// running (or install it to start at logon).
//
//	go run ./cmd/bot                 run everything until Ctrl+C
//	go run ./cmd/bot -no-dashboard   the same, without the web dashboard
//	go run ./cmd/bot schedule        print the next scheduled jobs
//	go run ./cmd/bot once JOB        run one job now: watch, trade-1, trade-2, trade-3, report
//	go run ./cmd/bot install         start the bot at logon (Windows Task Scheduler), hidden
//	go run ./cmd/bot uninstall       remove that task
//
// Schedule (Central, weekdays): trade runs at the times in
// internal/trade/limits.go (only run 3 buys), a stop-loss check every 15
// minutes from 8:45am to 2:30pm, and the report at 3:35pm. At startup it
// checks the Robinhood login and catches up missed reports. Missed trade runs
// and stop checks are never caught up.
//
// Mechanical work runs in-process. Claude Code runs headless (claude -p) only
// when there is a decision to make or a report to write, with a per-job tool
// allowlist (internal/bot/claude.go). Logs: trading/log/bot.log, and one file
// per Claude job in trading/log/claude/.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/bot"
	"github.com/JHove02/robinhood-reporter/internal/dashboard"
	"github.com/JHove02/robinhood-reporter/internal/market"
	"github.com/JHove02/robinhood-reporter/internal/report"
	"github.com/JHove02/robinhood-reporter/internal/rhauth"
	"github.com/JHove02/robinhood-reporter/internal/rhmcp"
	"github.com/JHove02/robinhood-reporter/internal/trade"
)

const (
	taskName    = "RobinHood-Reporter bot"
	oldTaskName = "RobinHood-Reporter trader watch"
	addr        = "127.0.0.1:8765"
	lockAddr    = "127.0.0.1:8766" // single-instance lock when the dashboard is off
)

func main() {
	noDash := flag.Bool("no-dashboard", false, "don't serve the dashboard")
	flag.Parse()
	if err := run(flag.Args(), *noDash); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string, noDash bool) error {
	if err := os.MkdirAll(filepath.Join("trading", "log"), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat("go.mod"); err != nil {
		return errors.New("run the bot from the repo root")
	}
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "install":
		return install()
	case "uninstall":
		return exec.Command("schtasks", "/Delete", "/TN", taskName, "/F").Run()
	case "schedule":
		printSchedule(func(f string, a ...any) { fmt.Printf(f+"\n", a...) })
		return nil
	}

	logFile, err := os.OpenFile(filepath.Join("trading", "log", "bot.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer logFile.Close()
	logger := log.New(io.MultiWriter(os.Stdout, logFile), "", log.LstdFlags)
	claudeBin, err := exec.LookPath("claude")
	if err != nil {
		return errors.New("the claude command isn't on PATH")
	}
	b := &bot.Bot{
		Now: time.Now, Connect: connect, Notify: notify, Logf: logger.Printf,
		TradingDir: "trading", ReportsDir: "reports", ConfigDir: "config",
		Claude: bot.CLI{Bin: claudeBin, Dir: ".", LogDir: filepath.Join("trading", "log", "claude"),
			Timeout: 30 * time.Minute, Now: time.Now},
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	switch cmd {
	case "once":
		if len(args) < 2 {
			return errors.New("usage: bot once watch|trade-1|trade-2|trade-3|report")
		}
		switch job := args[1]; job {
		case "watch":
			b.Watch(ctx)
		case "trade-1", "trade-2", "trade-3":
			b.TradeRun(ctx, int(job[6]-'0'))
		case "report":
			b.Report(ctx)
		default:
			return fmt.Errorf("unknown job %q", job)
		}
		return nil
	case "":
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}

	// The listener doubles as the single-instance lock.
	lnAddr := addr
	if noDash {
		lnAddr = lockAddr
	}
	ln, err := net.Listen("tcp", lnAddr)
	if err != nil {
		return fmt.Errorf("%s is in use: is the bot (or the dashboard) already running? %w", lnAddr, err)
	}
	defer ln.Close()
	if !noDash {
		var watch []string
		if w, err := report.LoadWatchlist(filepath.Join("config", "watchlist.local.json")); err == nil {
			watch = w
		}
		s, err := dashboard.New(addr, "reports", watch)
		if err != nil {
			return err
		}
		srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
		go func() {
			if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Printf("dashboard stopped: %v", err)
			}
		}()
		logger.Printf("dashboard: http://%s", addr)
	}
	logger.Printf("bot started (Ctrl+C to stop)")
	printSchedule(logger.Printf)
	b.Run(ctx)
	logger.Printf("bot stopped")
	return nil
}

// printSchedule lists the next trade runs and reports; the 15-minute stop
// checks are one line.
func printSchedule(logf func(string, ...any)) {
	logf("stop-loss checks every 15 minutes, 8:45am-2:30pm CT on weekdays (only while positions are open)")
	n := 0
	for _, s := range bot.Next(time.Now(), 200) {
		if s.Kind != bot.KindWatch && n < 8 {
			logf("  %s  %s", s.At.In(trade.Central).Format("Mon Jan 2 3:04pm"), s.Key[11:])
			n++
		}
	}
}

func connect(ctx context.Context) (market.Caller, func(), error) {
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

func notify(title, msg string) {
	_ = exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File",
		filepath.Join("scripts", "notify.ps1"), "-Title", title, "-Message", msg).Run()
}

// install registers one at-logon task that starts the bot hidden from the
// repo root, and removes the old stop-watch task if it exists.
func install() error {
	repo, err := os.Getwd()
	if err != nil {
		return err
	}
	_ = exec.Command("schtasks", "/Delete", "/TN", oldTaskName, "/F").Run()
	ps := fmt.Sprintf("Set-Location '%s'; go run ./cmd/bot *>> trading\\log\\bot-console.log", strings.ReplaceAll(repo, "'", "''"))
	tr := "powershell.exe -NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -Command \"" + ps + "\""
	out, err := exec.Command("schtasks", "/Create", "/TN", taskName, "/SC", "ONLOGON", "/TR", tr, "/F").CombinedOutput()
	if err != nil {
		return fmt.Errorf("schtasks: %v: %s", err, out)
	}
	fmt.Printf("installed %q: the bot starts at logon. Remove with: go run ./cmd/bot uninstall\n", taskName)
	return nil
}
