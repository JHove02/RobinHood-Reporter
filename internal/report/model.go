// Package report gathers the day's read-only market data, computes the
// numbers, and renders a Markdown report skeleton whose tables are filled by
// Go and whose prose sections are left as <!-- WRITE: --> placeholders for
// Claude. Numbers never pass through the model.
package report

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Num is a number the Robinhood MCP may send as a decimal string, a JSON
// number, or null. OK is false when absent or unparseable.
type Num struct {
	V  float64
	OK bool
}

func (n *Num) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*n = Num{}
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		*n = Num{}
		return nil // tolerate odd values; treat as missing
	}
	*n = Num{V: v, OK: true}
	return nil
}

func (n Num) MarshalJSON() ([]byte, error) {
	if !n.OK {
		return []byte("null"), nil
	}
	return json.Marshal(n.V)
}

// Move is one instrument's change over the report session.
type Move struct {
	Symbol    string  `json:"symbol"`
	Name      string  `json:"name,omitempty"`
	Price     float64 `json:"price"`
	Prev      float64 `json:"prev_close"`
	Change    float64 `json:"change"`
	ChangePct float64 `json:"change_pct"`
}

func newMove(symbol, name string, price, prev float64) Move {
	m := Move{Symbol: symbol, Name: name, Price: price, Prev: prev, Change: price - prev}
	if prev != 0 {
		m.ChangePct = (price - prev) / prev * 100
	}
	return m
}

// Ticker is a followed symbol with educational context.
type Ticker struct {
	Move
	High52      Num    `json:"high_52w"`
	Low52       Num    `json:"low_52w"`
	RangePct    Num    `json:"range_position_pct"` // 0 = at 52-week low, 100 = at high
	PE          Num    `json:"pe_ratio"`
	MarketCap   Num    `json:"market_cap"`
	Sector      string `json:"sector,omitempty"`
	Industry    string `json:"industry,omitempty"`
	RSI14       Num    `json:"rsi14"`
	TargetMean  Num    `json:"analyst_mean_target"`
	UpsidePct   Num    `json:"analyst_upside_pct"`
	Buy         int    `json:"analyst_buy"`
	Hold        int    `json:"analyst_hold"`
	Sell        int    `json:"analyst_sell"`
	HasAnalysts bool   `json:"has_analysts"`
}

// Earning is one scheduled earnings report.
type Earning struct {
	Symbol   string `json:"symbol"`
	Date     string `json:"date"`
	Timing   string `json:"timing,omitempty"` // am = before open, pm = after close
	Estimate Num    `json:"eps_estimate"`
	Verified bool   `json:"verified"`
	Followed bool   `json:"followed"`
}

// Data is everything the report needs, as computed by Go.
type Data struct {
	Date        string    `json:"date"`
	NextSession string    `json:"next_session"`
	Mode        string    `json:"mode"` // "live" (latest session, quotes) or "historical" (daily bars)
	GeneratedAt string    `json:"generated_at"`
	Indexes     []Move    `json:"indexes"`
	Broad       []Move    `json:"broad_etfs"`
	Sectors     []Move    `json:"sectors"` // sorted best to worst
	Tickers     []Ticker  `json:"tickers"`
	Movers      []Move    `json:"movers"` // sorted by size of move
	Earnings    []Earning `json:"earnings"`
	Notes       []string  `json:"notes,omitempty"` // data gaps the writer should mention
}

// Watchlist is the private config of followed tickers.
type Watchlist struct {
	Symbols []string `json:"symbols"`
}

var indexNames = map[string]string{
	"SPX": "S&P 500",
	"NDX": "Nasdaq-100",
	"DJX": "Dow Jones (shown at 1/100 scale)",
	"VIX": "VIX \"fear gauge\"",
}

var indexOrder = []string{"SPX", "NDX", "DJX", "VIX"}

var broadETFs = []struct{ Symbol, Name string }{
	{"SPY", "S&P 500 ETF"},
	{"QQQ", "Nasdaq-100 ETF"},
	{"DIA", "Dow Jones ETF"},
	{"IWM", "Russell 2000 ETF (small companies)"},
}

var sectorETFs = []struct{ Symbol, Name string }{
	{"XLK", "Technology"},
	{"XLC", "Communication Services"},
	{"XLY", "Consumer Discretionary"},
	{"XLP", "Consumer Staples"},
	{"XLE", "Energy"},
	{"XLF", "Financials"},
	{"XLV", "Health Care"},
	{"XLI", "Industrials"},
	{"XLB", "Materials"},
	{"XLRE", "Real Estate"},
	{"XLU", "Utilities"},
}
