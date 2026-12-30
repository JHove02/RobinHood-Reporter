// Command reporter builds the daily read-only market report data.
//
// Subcommands:
//
//	login   Log in to Robinhood in the browser (one time) and save credentials.
//	check   Connect without a browser and run a read-only smoke test. Use this
//	        to confirm unattended runs can refresh access.
//	call    call <tool> ['<json args>'] — make one guarded read-only call and
//	        print the raw JSON. For debugging and exploring response shapes.
//	schema  schema <tool> — print a tool's description and input schema from
//	        the server's tool list. Never calls the tool, so it works for
//	        denied tools too (e.g. to learn an order tool's parameters).
//	fetch   [-date YYYY-MM-DD] [-force] [-out DIR] [-watchlist FILE] — gather
//	        data and write the report skeleton for a session (default: latest).
//	        Prints the report path.
//	missing [-max N] — print sessions still needing a report, oldest first:
//	        those after the newest finished report (at most N), or only the
//	        latest session if none is finished yet.
//	check-report -date YYYY-MM-DD — is a written report done? Exit 0 when no
//	        WRITE placeholders are left (warns if prose is outside 800-1200
//	        words); exit 1 lists what to fix.
//
// Exit codes: 0 ok, 1 error, 2 usage, 3 browser login needed, 4 no trading
// session on the requested date, 5 a finished report already exists.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/guard"
	"github.com/JHove02/robinhood-reporter/internal/report"
	"github.com/JHove02/robinhood-reporter/internal/rhauth"
	"github.com/JHove02/robinhood-reporter/internal/rhmcp"
)

const (
	reportsDir    = "reports"
	watchlistPath = "config/watchlist.local.json"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "login":
		err = smokeTest(rhauth.Interactive)
	case "check":
		err = smokeTest(rhauth.Unattended)
	case "call":
		err = rawCall(os.Args[2:])
	case "schema":
		err = schema(os.Args[2:])
	case "fetch":
		err = fetch(os.Args[2:])
	case "check-report":
		err = checkReport(os.Args[2:])
	case "missing":
		err = missing(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		switch {
		case errors.Is(err, rhauth.ErrLoginRequired):
			os.Exit(3)
		case errors.Is(err, report.ErrNoSession):
			os.Exit(4)
		case errors.Is(err, report.ErrAlreadyFinished):
			os.Exit(5)
		}
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: reporter <login | check | call <tool> ['<json>'] | schema <tool> | fetch [-date D] [-force] [-out DIR] [-watchlist FILE] | missing [-max N] | check-report -date D>")
}

func fetch(args []string) error {
	fs := flag.NewFlagSet("fetch", flag.ContinueOnError)
	date := fs.String("date", "", "session date YYYY-MM-DD (default: latest session)")
	force := fs.Bool("force", false, "overwrite a finished report")
	out := fs.String("out", reportsDir, "reports directory")
	wl := fs.String("watchlist", watchlistPath, "followed tickers config")
	if err := fs.Parse(args); err != nil {
		return err
	}
	watch, err := report.LoadWatchlist(*wl)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	c, err := connect(ctx, rhauth.Unattended)
	if err != nil {
		return err
	}
	defer c.Close()
	f := report.NewFetcher(c)
	d, err := f.Fetch(ctx, *date, watch)
	if err != nil {
		return err
	}
	path, err := report.Write(*out, d, f.Raw, *force)
	if err != nil {
		return err
	}
	fmt.Println(path)
	return nil
}

func missing(args []string) error {
	fs := flag.NewFlagSet("missing", flag.ContinueOnError)
	max := fs.Int("max", 3, "catch up at most this many recent sessions")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, err := connect(ctx, rhauth.Unattended)
	if err != nil {
		return err
	}
	defer c.Close()
	_, sessions, err := report.NewFetcher(c).Sessions(ctx)
	if err != nil {
		return err
	}
	for _, d := range report.Missing(sessions, func(d string) bool { return report.Finished(reportsDir, d) }, *max) {
		fmt.Println(d)
	}
	return nil
}

// connect opens a guarded client. Unattended mode never opens a browser.
func connect(ctx context.Context, mode rhauth.Mode) (*rhmcp.Client, error) {
	store, err := rhauth.DefaultStore()
	if err != nil {
		return nil, err
	}
	h, err := rhauth.NewHandler(store, mode)
	if err != nil {
		return nil, err
	}
	return rhmcp.Connect(ctx, h)
}

func rawCall(args []string) error {
	if len(args) < 1 || len(args) > 2 {
		return errors.New("usage: reporter call <tool> ['<json args>']")
	}
	var params map[string]any
	if len(args) == 2 {
		if err := json.Unmarshal([]byte(args[1]), &params); err != nil {
			return fmt.Errorf("args must be a JSON object: %w", err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, err := connect(ctx, rhauth.Unattended)
	if err != nil {
		return err
	}
	defer c.Close()
	raw, err := c.Call(ctx, args[0], params)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(append(raw, '\n'))
	return err
}

// schema prints a tool's description and input schema without calling it.
func schema(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: reporter schema <tool>")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, err := connect(ctx, rhauth.Unattended)
	if err != nil {
		return err
	}
	defer c.Close()
	desc, raw, err := c.ToolSchema(ctx, args[0])
	if err != nil {
		return err
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, raw, "", "  "); err != nil {
		return err
	}
	fmt.Printf("%s\n\n%s\n", desc, pretty.String())
	return nil
}

func smokeTest(mode rhauth.Mode) error {
	timeout := 2 * time.Minute
	if mode == rhauth.Interactive {
		timeout = 12 * time.Minute // allow time for the browser login
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	c, err := connect(ctx, mode)
	if err != nil {
		return err
	}
	defer c.Close()

	names, err := c.ToolNames(ctx)
	if err != nil {
		return err
	}
	unknown := 0
	for _, n := range names {
		if guard.Decide(n) == guard.Deny && !slices.Contains(guard.KnownDenied, n) {
			unknown++
			fmt.Printf("note: new server tool %q is denied until reviewed\n", n)
		}
	}
	fmt.Printf("connected: %d tools on server (%d new/unreviewed)\n", len(names), unknown)

	raw, err := c.Call(ctx, "get_index_quotes", map[string]any{"symbols": []string{"SPX", "VIX"}})
	if err != nil {
		return err
	}
	fmt.Printf("get_index_quotes: %.300s\n", raw)
	return nil
}

func checkReport(args []string) error {
	fs := flag.NewFlagSet("check-report", flag.ContinueOnError)
	date := fs.String("date", "", "report date (YYYY-MM-DD)")
	if err := fs.Parse(args); err != nil || *date == "" {
		return errors.New("usage: reporter check-report -date YYYY-MM-DD")
	}
	c, err := report.CheckReport(reportsDir, *date)
	if err != nil {
		return err
	}
	fmt.Println(c)
	if !c.OK() {
		return errors.New("report not finished")
	}
	return nil
}
