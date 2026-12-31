package report

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeCaller replays responses recorded from the live server on 2026-12-06
// (Sunday; latest session Friday 2026-12-04) with watchlist AAPL, MSFT.
type fakeCaller struct {
	dir     string
	calls   []string
	rsiArgs map[string]any
}

func (f *fakeCaller) Call(_ context.Context, tool string, args map[string]any) (json.RawMessage, error) {
	f.calls = append(f.calls, tool)
	if tool == "get_equity_technical_indicators" {
		f.rsiArgs = args
	}
	name := ""
	syms, _ := args["symbols"].([]string)
	switch tool {
	case "get_equity_quotes":
		switch {
		case slices.Equal(syms, []string{"SPY"}):
			name = "sessions_spy_quote"
		case slices.Contains(syms, "XLK"):
			name = "equities_quotes_0"
		default:
			name = "movers_quotes_0"
		}
	case "get_equity_historicals":
		if slices.Equal(syms, []string{"SPY"}) {
			name = "sessions_spy_bars"
		} else {
			name = "equities_bars_0"
		}
	case "get_earnings_calendar":
		if _, ok := args["symbols"]; ok {
			name = "earnings_followed"
		} else {
			name = "earnings_large_caps"
		}
	default:
		name = map[string]string{
			"get_indexes":                     "indexes",
			"get_index_historicals":           "index_bars",
			"get_index_quotes":                "index_quotes",
			"get_equity_fundamentals":         "fundamentals_0",
			"get_equity_technical_indicators": "rsi_0",
			"get_equity_analyst_ratings":      "analyst_ratings",
			"get_popular_watchlists":          "popular_lists",
			"get_watchlist_items":             "movers_items",
		}[tool]
	}
	b, err := os.ReadFile(filepath.Join(f.dir, name+".json"))
	if err != nil {
		return nil, fmt.Errorf("fake: no fixture for %s (%s): %w", tool, name, err)
	}
	return b, nil
}

func newTestFetcher(dir string) (*Fetcher, *fakeCaller) {
	fc := &fakeCaller{dir: dir}
	f := NewFetcher(fc)
	f.Now = func() time.Time { return time.Date(2026, 12, 6, 18, 0, 0, 0, Eastern) }
	return f, fc
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.01 }

func findMove(ms []Move, sym string) (Move, bool) {
	for _, m := range ms {
		if m.Symbol == sym {
			return m, true
		}
	}
	return Move{}, false
}

func TestFetchLive(t *testing.T) {
	f, _ := newTestFetcher("testdata/live")
	d, err := f.Fetch(context.Background(), "", []string{"AAPL", "MSFT"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Date != "2026-12-04" || d.Mode != "live" || d.NextSession != "2026-12-07" {
		t.Fatalf("date/mode/next = %s/%s/%s", d.Date, d.Mode, d.NextSession)
	}
	spx, ok := findMove(d.Indexes, "SPX")
	if !ok || !near(spx.Price, 7297.07) || !near(spx.Prev, 7405.98) || !near(spx.ChangePct, -1.4706) {
		t.Errorf("SPX = %+v", spx)
	}
	spy, ok := findMove(d.Broad, "SPY")
	if !ok || !near(spy.Price, 728.14) || !near(spy.Prev, 739.18) {
		t.Errorf("SPY = %+v", spy)
	}
	if len(d.Sectors) != 11 || d.Sectors[0].Symbol != "XLV" || d.Sectors[10].Symbol != "XLK" {
		t.Errorf("sectors not ranked best to worst: first %s last %s (n=%d)", d.Sectors[0].Symbol, d.Sectors[len(d.Sectors)-1].Symbol, len(d.Sectors))
	}
	for i := 1; i < len(d.Sectors); i++ {
		if d.Sectors[i].ChangePct > d.Sectors[i-1].ChangePct {
			t.Errorf("sectors out of order at %d", i)
		}
	}
	if len(d.Tickers) != 2 {
		t.Fatalf("tickers = %d, want 2", len(d.Tickers))
	}
	for _, tk := range d.Tickers {
		if !tk.RSI14.OK || !tk.RangePct.OK || !tk.HasAnalysts || !tk.UpsidePct.OK {
			t.Errorf("%s missing enrichment: %+v", tk.Symbol, tk)
		}
	}
	if len(d.Movers) == 0 || len(d.Movers) > 10 {
		t.Errorf("movers = %d", len(d.Movers))
	}
	for i, m := range d.Movers {
		if m.Price < minMoverPrice {
			t.Errorf("penny stock %s in movers", m.Symbol)
		}
		if i > 0 && math.Abs(m.ChangePct) > math.Abs(d.Movers[i-1].ChangePct) {
			t.Errorf("movers not sorted by size at %d", i)
		}
	}
	if !slices.ContainsFunc(d.Earnings, func(e Earning) bool { return e.Symbol == "TOL" && e.Date == "2026-12-07" }) {
		t.Errorf("earnings missing TOL on next session: %+v", d.Earnings)
	}
}

func TestFetchHistorical(t *testing.T) {
	f, fc := newTestFetcher("testdata/hist")
	d, err := f.Fetch(context.Background(), "2026-12-03", []string{"AAPL", "MSFT"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Mode != "historical" {
		t.Fatalf("mode = %s", d.Mode)
	}
	spy, _ := findMove(d.Broad, "SPY")
	if !near(spy.Price, 739.18) || !near(spy.Prev, 738.86) {
		t.Errorf("SPY = %+v", spy)
	}
	if len(d.Movers) != 0 {
		t.Errorf("historical report should not include today's movers list")
	}
	if slices.Contains(fc.calls, "get_index_quotes") {
		t.Errorf("historical report must not use live index quotes")
	}
	// end_time includes the bar that begins on it, so it must be the report
	// date itself; date+1 returned the next session's RSI (seen 2026-12-10).
	if got := fc.rsiArgs["end_time"]; got != "2026-12-03" {
		t.Errorf("RSI end_time = %v, want the report date 2026-12-03", got)
	}
}

func TestLastOnOrBefore(t *testing.T) {
	s := []seriesPoint{
		{"2026-12-09T00:00:00Z", Num{V: 40, OK: true}},
		{"2026-12-10T00:00:00Z", Num{V: 31, OK: true}},
		{"2026-12-11T00:00:00Z", Num{V: 33, OK: true}},
	}
	if v, ok := lastOnOrBefore(s, "2026-12-10"); !ok || v.Value.V != 31 || v.BeginsAt[:10] != "2026-12-10" {
		t.Errorf("got %v %v, want 31", v, ok)
	}
	if _, ok := lastOnOrBefore(s, "2026-12-08"); ok {
		t.Errorf("want no value before the first bar")
	}
}

// staleRSICaller serves RSI bars from the session before the report date, as
// the live server did on the evening of 2026-12-14.
type staleRSICaller struct{ *fakeCaller }

func (c staleRSICaller) Call(ctx context.Context, tool string, args map[string]any) (json.RawMessage, error) {
	b, err := c.fakeCaller.Call(ctx, tool, args)
	if tool == "get_equity_technical_indicators" {
		b = json.RawMessage(strings.ReplaceAll(string(b), "2026-12-04T", "2026-12-03T"))
	}
	return b, err
}

func TestFetchNotesStaleRSI(t *testing.T) {
	isRSI := func(n string) bool { return strings.HasPrefix(n, "RSI for ") }
	f, fc := newTestFetcher("testdata/live")
	d, err := f.Fetch(context.Background(), "", []string{"AAPL", "MSFT"})
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(d.Notes, isRSI) {
		t.Errorf("same-day RSI should not be noted: %q", d.Notes)
	}
	f = NewFetcher(staleRSICaller{fc})
	f.Now = func() time.Time { return time.Date(2026, 12, 6, 18, 0, 0, 0, Eastern) }
	if d, err = f.Fetch(context.Background(), "", []string{"AAPL", "MSFT"}); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(d.Notes, isRSI)
	if i < 0 || !strings.Contains(d.Notes[i], "AAPL (2026-12-03)") || !strings.Contains(d.Notes[i], "MSFT (2026-12-03)") {
		t.Errorf("stale RSI not noted per ticker: %q", d.Notes)
	}
}

// rolledCaller replays the live fixtures as they look late on the session's
// evening (seen 2026-12-15, 8:31pm ET): every quote's previous_close has
// rolled forward to the session's own close. Daily bars carry the real prior
// close.
type rolledCaller struct {
	*fakeCaller
	quotes map[string][2]string // symbol -> {prior close, session close}
}

func (c *rolledCaller) Call(ctx context.Context, tool string, args map[string]any) (json.RawMessage, error) {
	syms, _ := args["symbols"].([]string)
	if tool == "get_equity_historicals" && !slices.Equal(syms, []string{"SPY"}) {
		type bar struct {
			BeginsAt   string `json:"begins_at"`
			ClosePrice string `json:"close_price"`
		}
		var res []map[string]any
		for _, s := range syms {
			q := c.quotes[s]
			res = append(res, map[string]any{"symbol": s, "bars": []bar{
				{"2026-12-03T00:00:00Z", q[0]}, {"2026-12-04T00:00:00Z", q[1]},
			}})
		}
		return json.Marshal(map[string]any{"data": map[string]any{"results": res}})
	}
	b, err := c.fakeCaller.Call(ctx, tool, args)
	if err != nil || tool != "get_equity_quotes" || slices.Equal(syms, []string{"SPY"}) {
		return b, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	for _, r := range m["data"].(map[string]any)["results"].([]any) {
		r := r.(map[string]any)
		q := r["quote"].(map[string]any)
		closeP := q["last_trade_price"].(string)
		c.quotes[r["symbol"].(string)] = [2]string{q["adjusted_previous_close"].(string), closeP}
		q["previous_close"], q["adjusted_previous_close"], q["previous_close_date"] = closeP, closeP, "2026-12-04"
	}
	return json.Marshal(m)
}

func TestFetchRolledPreviousClose(t *testing.T) {
	_, fc := newTestFetcher("testdata/live")
	f := NewFetcher(&rolledCaller{fakeCaller: fc, quotes: map[string][2]string{}})
	f.Now = func() time.Time { return time.Date(2026, 12, 6, 18, 0, 0, 0, Eastern) }
	d, err := f.Fetch(context.Background(), "", []string{"AAPL", "MSFT"})
	if err != nil {
		t.Fatal(err)
	}
	// Same moves as TestFetchLive, not 0% against the session's own close.
	spy, ok := findMove(d.Broad, "SPY")
	if !ok || !near(spy.Price, 728.14) || !near(spy.Prev, 739.18) {
		t.Errorf("SPY = %+v, want 728.14 vs 739.18", spy)
	}
	if len(d.Sectors) != 11 || d.Sectors[0].Symbol != "XLV" || d.Sectors[10].Symbol != "XLK" {
		t.Errorf("sectors: first %s last %s (n=%d)", d.Sectors[0].Symbol, d.Sectors[len(d.Sectors)-1].Symbol, len(d.Sectors))
	}
	for _, tk := range d.Tickers {
		if math.Abs(tk.ChangePct) < 0.001 {
			t.Errorf("%s change = %v, want the real daily move", tk.Symbol, tk.ChangePct)
		}
	}
}

func TestFetchRejectsNonSession(t *testing.T) {
	f, _ := newTestFetcher("testdata/live")
	if _, err := f.Fetch(context.Background(), "2026-12-05", nil); err == nil || !strings.Contains(err.Error(), "no trading session") {
		t.Fatalf("Saturday: err = %v, want ErrNoSession", err)
	}
}

func TestRenderAndFinished(t *testing.T) {
	f, _ := newTestFetcher("testdata/live")
	d, err := f.Fetch(context.Background(), "", []string{"AAPL", "MSFT"})
	if err != nil {
		t.Fatal(err)
	}
	md := Render(d)
	for _, id := range []string{"one-sentence", "big-picture", "sectors", "your-tickers", "movers", "concept", "tomorrow", "changes"} {
		if !strings.Contains(md, WriteMarker+" "+id+" |") {
			t.Errorf("missing placeholder %q", id)
		}
	}
	if !strings.Contains(md, "| S&P 500 | SPX | 7,297.07 | -108.91 | -1.47% |") {
		t.Errorf("SPX row not rendered as expected")
	}

	dir := t.TempDir()
	if _, err := Write(dir, d, f.Raw, false); err != nil {
		t.Fatal(err)
	}
	if Finished(dir, d.Date) {
		t.Fatal("skeleton with placeholders counted as finished")
	}
	if err := os.WriteFile(ReportPath(dir, d.Date), []byte("# done\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !Finished(dir, d.Date) {
		t.Fatal("report without placeholders not counted as finished")
	}
	if _, err := Write(dir, d, f.Raw, false); err != ErrAlreadyFinished {
		t.Fatalf("overwrite finished report: err = %v, want ErrAlreadyFinished", err)
	}
	if _, err := os.Stat(filepath.Join(dir, d.Date, "raw", "index_quotes.json")); err != nil {
		t.Errorf("raw responses not saved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, HistoryDir, d.Date+".json")); err != nil {
		t.Errorf("history copy not saved: %v", err)
	}
}

func TestMissing(t *testing.T) {
	sessions := []string{"2026-11-30", "2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04"}
	none := func(string) bool { return false }
	if got := Missing(sessions, none, 3); !slices.Equal(got, []string{"2026-12-04"}) {
		t.Errorf("first start = %v, want only latest", got)
	}
	upTo := func(last string) func(string) bool { return func(d string) bool { return d <= last } }
	if got := Missing(sessions, upTo("2026-12-04"), 3); len(got) != 0 {
		t.Errorf("all done = %v", got)
	}
	if got := Missing(sessions, upTo("2026-12-02"), 3); !slices.Equal(got, []string{"2026-12-03", "2026-12-04"}) {
		t.Errorf("two behind = %v", got)
	}
	if got := Missing(sessions, upTo("2026-11-30"), 3); !slices.Equal(got, []string{"2026-12-02", "2026-12-03", "2026-12-04"}) {
		t.Errorf("capped = %v", got)
	}
}

func TestNextSession(t *testing.T) {
	cases := map[string]string{
		"2026-12-04": "2026-12-07",
		"2026-12-07": "2026-12-08",
		"2026-12-05": "2026-12-07",
		"2026-12-31": "2027-01-04", // New Year's Day on a Friday
		"2027-01-15": "2027-01-19", // Martin Luther King Jr. Day
		"2027-02-12": "2027-02-16", // Presidents' Day
		"2027-03-25": "2027-03-29", // Good Friday
		"2026-04-02": "2026-04-06", // Good Friday
		"2027-05-28": "2027-06-01", // Memorial Day
		"2027-06-17": "2027-06-21", // Juneteenth on Saturday, observed Friday
		"2027-07-02": "2027-07-06", // July 4 on Sunday, observed Monday
		"2027-09-03": "2027-09-07", // Labor Day
		"2027-11-24": "2027-11-26", // Thanksgiving
		"2027-12-23": "2027-12-27", // Christmas on Saturday, observed Friday
		"2027-12-30": "2027-12-31", // New Year's Day on Saturday: Friday stays open
	}
	for in, want := range cases {
		if got := nextSession(in); got != want {
			t.Errorf("nextSession(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestNumAndFormatting(t *testing.T) {
	var n struct{ A, B, C, D Num }
	if err := json.Unmarshal([]byte(`{"A":"1.50","B":2,"C":null,"D":"x"}`), &n); err != nil {
		t.Fatal(err)
	}
	if !n.A.OK || n.A.V != 1.5 || !n.B.OK || n.C.OK || n.D.OK {
		t.Errorf("Num parse: %+v", n)
	}
	if got := num(1234567.891); got != "1,234,567.89" {
		t.Errorf("num = %s", got)
	}
	if got := num(-108.91); got != "-108.91" {
		t.Errorf("num negative = %s", got)
	}
	if pct(1.234) != "+1.23%" || pct(-1.5) != "-1.50%" {
		t.Errorf("pct formatting")
	}
}
