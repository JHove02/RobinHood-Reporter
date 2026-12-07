package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/report"
)

const testMD = `# Market Recap: Friday, December 4, 2026

Stocks fell on Friday.

## Big picture

The S&P 500 fell. <script>alert(1)</script> [Source](https://example.com/a)

| Index | Symbol | Level |
|---|---|---|
| S&P 500 | SPX | 7,297.07 |

## Sectors

Health care led.

## Your tickers

AAPL slipped.

_52-wk range: 0% = yearly low._

## Biggest movers

Some movers.

## Concept of the day

Market-cap weighting.

## Tomorrow

Earnings ahead.

## What I changed and why

No changes today.

---
_Data: Robinhood MCP_
`

func testServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	d := report.Data{
		Date: "2026-12-04", NextSession: "2026-12-07", Mode: "live",
		Indexes: []report.Move{{Symbol: "SPX", Name: "S&P 500", Price: 7297.07, Prev: 7405.98, ChangePct: -1.47}},
		Broad:   []report.Move{{Symbol: "SPY", Name: "S&P 500 ETF", Price: 728.14, ChangePct: -1.49}},
		Sectors: []report.Move{
			{Symbol: "XLV", Name: "Health care", Price: 150, ChangePct: 0.8},
			{Symbol: "XLK", Name: "Technology", Price: 250, ChangePct: -2.9},
		},
		Tickers: []report.Ticker{{
			Move:   report.Move{Symbol: "AAPL", Name: "Apple", Price: 200, ChangePct: -0.5},
			High52: report.Num{V: 260, OK: true}, Low52: report.Num{V: 170, OK: true},
			RangePct: report.Num{V: 33.3, OK: true}, RSI14: report.Num{V: 41.2, OK: true},
			TargetMean: report.Num{V: 240, OK: true}, UpsidePct: report.Num{V: 20, OK: true},
			Buy: 20, Hold: 10, Sell: 2, HasAnalysts: true,
		}},
		Earnings: []report.Earning{{Symbol: "MSFT", Date: "2026-12-07", Timing: "pm", Followed: true}},
		Notes:    []string{"Movers list was short today."},
	}
	b, _ := json.Marshal(d)
	os.MkdirAll(filepath.Join(dir, d.Date), 0o755)
	os.WriteFile(filepath.Join(dir, d.Date, "data.json"), b, 0o644)
	os.WriteFile(filepath.Join(dir, d.Date+".md"), []byte(testMD), 0o644)
	os.WriteFile(filepath.Join(dir, "concepts.json"), []byte(`[{"date":"2026-12-04","concept":"Market-cap weighting"}]`), 0o644)
	s, err := New("127.0.0.1:8765", dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func get(t *testing.T, h http.Handler, host, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.Host = host
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestHostCheckBlocksRebinding(t *testing.T) {
	h := testServer(t).Handler()
	for _, host := range []string{"evil.example:8765", "127.0.0.1:9999", "localhost", ""} {
		if w := get(t, h, host, "/"); w.Code != http.StatusForbidden {
			t.Errorf("host %q: status %d, want 403", host, w.Code)
		}
	}
	for _, host := range []string{"127.0.0.1:8765", "localhost:8765"} {
		if w := get(t, h, host, "/static/app.css"); w.Code != http.StatusOK {
			t.Errorf("host %q: status %d, want 200", host, w.Code)
		}
	}
}

func TestTodayPage(t *testing.T) {
	w := get(t, testServer(t).Handler(), "127.0.0.1:8765", "/")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	body := w.Body.String()
	for _, want := range []string{
		"Market recap: Friday, December 4, 2026",
		"Stocks fell on Friday.",                // intro
		"Health care led.",                      // section prose
		`class="divbar-bar down"`,               // sector bars
		`href="/ticker/AAPL"`,                   // ticker card link
		"20 buy",                                // analyst split
		"Movers list was short",                 // data notes
		`href="/concepts#market-cap-weighting"`, // taught concept linked from help
		`rel="noopener noreferrer" target="_blank" href="https://example.com/a"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("today page missing %q", want)
		}
	}
	for _, bad := range []string{"<script>alert(1)</script>", "| S&amp;P 500 | SPX", "_52-wk", "_Data:"} {
		if strings.Contains(body, bad) {
			t.Errorf("today page contains %q", bad)
		}
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Errorf("CSP = %q", csp)
	}
}

func TestBadSymbolRejected(t *testing.T) {
	h := testServer(t).Handler()
	for _, p := range []string{"/ticker/%3Cscript%3E", "/api/bars/AAPL%22x"} {
		if w := get(t, h, "127.0.0.1:8765", p); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", p, w.Code)
		}
	}
}

func TestSplitSections(t *testing.T) {
	intro, secs := splitSections(testMD)
	if intro != "Stocks fell on Friday." {
		t.Errorf("intro = %q", intro)
	}
	if got := secs["Your tickers"]; got != "AAPL slipped." {
		t.Errorf("Your tickers = %q", got)
	}
	if got := secs["What I changed and why"]; got != "No changes today." {
		t.Errorf("changes = %q", got)
	}
}

func TestNextClose(t *testing.T) {
	cases := map[string]string{
		"2026-12-04T15:00:00-05:00": "2026-12-04T16:00:00-05:00", // Friday before close
		"2026-12-04T16:30:00-05:00": "2026-12-07T16:00:00-05:00", // Friday after close -> Monday
		"2026-12-06T12:00:00-05:00": "2026-12-07T16:00:00-05:00", // Sunday
	}
	for in, want := range cases {
		now, _ := time.Parse(time.RFC3339, in)
		if got := nextClose(now).Format(time.RFC3339); got != want {
			t.Errorf("nextClose(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestCacheServesWithoutCalling(t *testing.T) {
	l := NewLive()
	l.cache[`get_equity_quotes{"symbols":["AAPL"]}`] = cacheEntry{raw: json.RawMessage(`{"ok":1}`), expires: time.Now().Add(time.Minute)}
	// No client and no credentials: a cache hit must not try to connect.
	raw, err := l.Call(t.Context(), "get_equity_quotes", map[string]any{"symbols": []string{"AAPL"}}, ttlQuote)
	if err != nil || string(raw) != `{"ok":1}` {
		t.Fatalf("got %s, %v", raw, err)
	}
}

func TestReportsAndConceptsPages(t *testing.T) {
	h := testServer(t).Handler()
	host := "127.0.0.1:8765"

	w := get(t, h, host, "/reports")
	if w.Code != http.StatusOK {
		t.Fatalf("/reports status %d", w.Code)
	}
	for _, want := range []string{`href="/reports/2026-12-04"`, "Friday, December 4, 2026", "Stocks fell on Friday.", "-1.47%", `href="/concepts#market-cap-weighting"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("/reports missing %q", want)
		}
	}

	w = get(t, h, host, "/reports/2026-12-04")
	if w.Code != http.StatusOK {
		t.Fatalf("/reports/DATE status %d", w.Code)
	}
	body := w.Body.String()
	if strings.Contains(body, `id="strip-list"`) {
		t.Error("past report shows the live strip")
	}
	for _, want := range []string{"Health care led.", `href="/reports">All reports`, `id="concept"`} {
		if !strings.Contains(body, want) {
			t.Errorf("past report missing %q", want)
		}
	}
	if w := get(t, h, host, "/"); !strings.Contains(w.Body.String(), `id="strip-list"`) {
		t.Error("Today page lost the live strip")
	}
	if w := get(t, h, host, "/reports/2026-12-03"); w.Code != http.StatusNotFound {
		t.Errorf("missing report: status %d, want 404", w.Code)
	}
	if w := get(t, h, host, "/reports/..%2Fsecret"); w.Code != http.StatusBadRequest {
		t.Errorf("bad date: status %d, want 400", w.Code)
	}

	w = get(t, h, host, "/concepts")
	if w.Code != http.StatusOK {
		t.Fatalf("/concepts status %d", w.Code)
	}
	for _, want := range []string{`id="market-cap-weighting"`, "Market-cap weighting", `href="/reports/2026-12-04#concept"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("/concepts missing %q", want)
		}
	}
}

func TestEmptyReportsDir(t *testing.T) {
	s, err := New("127.0.0.1:8765", t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	for _, p := range []string{"/", "/reports", "/concepts"} {
		if w := get(t, h, "127.0.0.1:8765", p); w.Code != http.StatusOK {
			t.Errorf("%s with no reports: status %d", p, w.Code)
		}
	}
}
