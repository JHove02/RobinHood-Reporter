// Command dashboard serves the local, read-only market dashboard at
// http://127.0.0.1:8765 (loopback only).
//
//	go run ./cmd/dashboard [-addr 127.0.0.1:8765] [-reports reports] [-watchlist config/watchlist.local.json]
//
// It reads saved reports from disk and live market data through the guarded
// MCP client (market-data tools only). It never opens a browser to log in:
// when the login has expired, pages show a banner telling you to run
// `go run ./cmd/reporter login`.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/dashboard"
	"github.com/JHove02/robinhood-reporter/internal/report"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8765", "listen address (must be loopback)")
	reports := flag.String("reports", "reports", "reports directory")
	watchPath := flag.String("watchlist", "config/watchlist.local.json", "followed tickers")
	flag.Parse()

	host, _, err := net.SplitHostPort(*addr)
	if err != nil {
		log.Fatal(err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		log.Fatalf("refusing to listen on %s: the dashboard is loopback-only", *addr)
	}

	var watch []string
	if w, err := report.LoadWatchlist(*watchPath); err == nil {
		watch = w
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Fatalf("watchlist: %v", err)
	}

	s, err := dashboard.New(*addr, *reports, watch)
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{
		Addr:              *addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	fmt.Printf("Market dashboard: http://%s  (Ctrl+C to stop)\n", *addr)
	log.Fatal(srv.ListenAndServe())
}
