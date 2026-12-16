// Package market loads daily price bars and earnings history for the trading
// strategies, through the guarded MCP client (market-data tools only), and
// caches them on disk so backtests and scans don't refetch years of history.
package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Caller is the guarded MCP client (rhmcp.Client satisfies it).
type Caller interface {
	Call(ctx context.Context, tool string, args map[string]any) (json.RawMessage, error)
}

// Bar is one daily OHLCV bar. Date is the session date (YYYY-MM-DD).
type Bar struct {
	Date   string  `json:"d"`
	Open   float64 `json:"o"`
	High   float64 `json:"h"`
	Low    float64 `json:"l"`
	Close  float64 `json:"c"`
	Volume float64 `json:"v"`
}

// Earnings is one quarterly report. HasActual is false until it is reported.
type Earnings struct {
	Date      string  `json:"date"`
	Timing    string  `json:"timing"` // "am" (before open) or "pm" (after close)
	Estimate  float64 `json:"estimate"`
	Actual    float64 `json:"actual"`
	HasActual bool    `json:"has_actual"`
	HasEst    bool    `json:"has_estimate"`
}

// Adjustment is the corporate-action adjustment used for every bar request:
// split-adjusted prices, the server's recommended default for backtesting.
// Not "all": Robinhood's dividend adjustment subtracts cumulative dividends
// from past prices, which drives older prices negative (checked 2026-12-15:
// AVGO and BLK went below -$100). Returns are therefore price returns,
// without dividends, for the strategies and for SPY alike.
const Adjustment = "split"

// Universe is config/universe.json.
type Universe struct {
	Index   string   `json:"index"`
	AsOf    string   `json:"as_of"`
	Source  string   `json:"source"`
	Symbols []string `json:"symbols"`
}

// LoadUniverse reads the universe file.
func LoadUniverse(path string) (*Universe, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var u Universe
	if err := json.Unmarshal(b, &u); err != nil {
		return nil, fmt.Errorf("market: parse %s: %w", path, err)
	}
	if len(u.Symbols) == 0 {
		return nil, fmt.Errorf("market: %s lists no symbols", path)
	}
	return &u, nil
}

// Store fetches and caches market data under Dir.
type Store struct {
	Dir string
	C   Caller // nil means offline: cache only
	Now func() time.Time
	// MaxAge is how old a cache file may be before it is refetched.
	MaxAge time.Duration
	// Refresh forces refetching everything.
	Refresh bool
	// Log receives progress lines; nil discards them.
	Log func(format string, args ...any)
}

// NewStore returns a store with a 12-hour cache.
func NewStore(dir string, c Caller) *Store {
	return &Store{Dir: dir, C: c, Now: time.Now, MaxAge: 12 * time.Hour}
}

// ErrOffline means data is missing from the cache and there is no client.
var ErrOffline = errors.New("market: data not cached and no Robinhood connection")

type barFile struct {
	Symbol     string    `json:"symbol"`
	Start      string    `json:"start"`
	Adjustment string    `json:"adjustment"`
	FetchedAt  time.Time `json:"fetched_at"`
	Bars       []Bar     `json:"bars"`
}

type earningsFile struct {
	Symbol    string     `json:"symbol"`
	FetchedAt time.Time  `json:"fetched_at"`
	Reports   []Earnings `json:"reports"`
}

func (s *Store) logf(format string, args ...any) {
	if s.Log != nil {
		s.Log(format, args...)
	}
}

func (s *Store) fresh(t time.Time) bool {
	return !s.Refresh && s.Now().Sub(t) < s.MaxAge
}

func cacheName(sym string) string {
	return strings.NewReplacer(".", "_", "/", "_").Replace(sym) + ".json"
}

// Bars returns split-adjusted daily bars from start (YYYY-MM-DD)
// to the latest completed session, for each symbol. Symbols the server has no
// data for are omitted from the map.
func (s *Store) Bars(ctx context.Context, symbols []string, start string) (map[string][]Bar, error) {
	out := map[string][]Bar{}
	var need []string
	for _, sym := range symbols {
		var f barFile
		if readJSON(filepath.Join(s.Dir, "bars", cacheName(sym)), &f) == nil &&
			f.Adjustment == Adjustment && f.Start <= start && s.fresh(f.FetchedAt) {
			out[sym] = trimBefore(f.Bars, start)
			continue
		}
		need = append(need, sym)
	}
	if len(need) == 0 {
		return out, nil
	}
	if s.C == nil {
		return nil, fmt.Errorf("%w: bars for %s", ErrOffline, strings.Join(need, ", "))
	}
	end := s.Now().UTC().AddDate(0, 0, 1).Format("2006-01-02")
	const chunk = 3 // 17 years of bars is ~2 MB+ per symbol; the client caps a response at 16 MB
	for i := 0; i < len(need); i += chunk {
		part := need[i:min(i+chunk, len(need))]
		s.logf("fetching daily bars %d-%d of %d: %s", i+1, i+len(part), len(need), strings.Join(part, " "))
		raw, err := s.C.Call(ctx, "get_equity_historicals", map[string]any{
			"symbols": part, "interval": "day", "adjustment_type": Adjustment,
			"start_time": start, "end_time": end,
		})
		if err != nil {
			return nil, err
		}
		got, err := parseBars(raw)
		if err != nil {
			return nil, err
		}
		for _, sym := range part {
			bars, ok := got[sym]
			if !ok || len(bars) == 0 {
				s.logf("no bars returned for %s", sym)
				continue
			}
			out[sym] = bars
			f := barFile{Symbol: sym, Start: start, Adjustment: Adjustment, FetchedAt: s.Now(), Bars: bars}
			if err := writeJSON(filepath.Join(s.Dir, "bars", cacheName(sym)), f); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// Earnings returns each symbol's trailing (up to 8) quarterly reports,
// oldest first, including the next upcoming one (HasActual false).
func (s *Store) Earnings(ctx context.Context, symbols []string) (map[string][]Earnings, error) {
	out := map[string][]Earnings{}
	for i, sym := range symbols {
		path := filepath.Join(s.Dir, "earnings", cacheName(sym))
		var f earningsFile
		if readJSON(path, &f) == nil && s.fresh(f.FetchedAt) {
			out[sym] = f.Reports
			continue
		}
		if s.C == nil {
			return nil, fmt.Errorf("%w: earnings for %s", ErrOffline, sym)
		}
		if i%20 == 0 {
			s.logf("fetching earnings %d of %d", i+1, len(symbols))
		}
		raw, err := s.C.Call(ctx, "get_earnings_results", map[string]any{"symbol": sym})
		if err != nil {
			return nil, err
		}
		reps, err := parseEarnings(raw)
		if err != nil {
			return nil, fmt.Errorf("market: earnings %s: %w", sym, err)
		}
		out[sym] = reps
		if err := writeJSON(path, earningsFile{Symbol: sym, FetchedAt: s.Now(), Reports: reps}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// --- response parsing ---

type numStr struct {
	V  float64
	OK bool
}

func (n *numStr) UnmarshalJSON(b []byte) error {
	t := strings.Trim(string(b), `"`)
	if t == "" || t == "null" {
		*n = numStr{}
		return nil
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil {
		*n = numStr{}
		return nil
	}
	*n = numStr{V: v, OK: true}
	return nil
}

func parseBars(raw []byte) (map[string][]Bar, error) {
	var r struct {
		Data struct {
			Results []struct {
				Symbol string `json:"symbol"`
				Bars   []struct {
					BeginsAt     string `json:"begins_at"`
					Open         numStr `json:"open_price"`
					High         numStr `json:"high_price"`
					Low          numStr `json:"low_price"`
					Close        numStr `json:"close_price"`
					Volume       numStr `json:"volume"`
					Interpolated bool   `json:"interpolated"`
				} `json:"bars"`
			} `json:"results"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("market: parse bars: %w", err)
	}
	out := map[string][]Bar{}
	for _, res := range r.Data.Results {
		var bars []Bar
		for _, b := range res.Bars {
			if b.Interpolated || !b.Open.OK || !b.High.OK || !b.Low.OK || !b.Close.OK || len(b.BeginsAt) < 10 {
				continue
			}
			bars = append(bars, Bar{Date: b.BeginsAt[:10], Open: b.Open.V, High: b.High.V, Low: b.Low.V, Close: b.Close.V, Volume: b.Volume.V})
		}
		sort.Slice(bars, func(i, j int) bool { return bars[i].Date < bars[j].Date })
		out[res.Symbol] = dedupe(bars)
	}
	return out, nil
}

func parseEarnings(raw []byte) ([]Earnings, error) {
	var r struct {
		Data struct {
			Results []struct {
				EPS struct {
					Estimate numStr `json:"estimate"`
					Actual   numStr `json:"actual"`
				} `json:"eps"`
				Report struct {
					Date   string `json:"date"`
					Timing string `json:"timing"`
				} `json:"report"`
			} `json:"results"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	var out []Earnings
	for _, x := range r.Data.Results {
		if x.Report.Date == "" {
			continue
		}
		out = append(out, Earnings{
			Date: x.Report.Date, Timing: x.Report.Timing,
			Estimate: x.EPS.Estimate.V, HasEst: x.EPS.Estimate.OK,
			Actual: x.EPS.Actual.V, HasActual: x.EPS.Actual.OK,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out, nil
}

func dedupe(bars []Bar) []Bar {
	out := bars[:0]
	for i, b := range bars {
		if i > 0 && b.Date == bars[i-1].Date {
			continue
		}
		out = append(out, b)
	}
	return out
}

func trimBefore(bars []Bar, start string) []Bar {
	i := sort.Search(len(bars), func(i int) bool { return bars[i].Date >= start })
	return bars[i:]
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Validate reports symbols whose bars contain a non-positive price or a low
// above the high: signs of a bad adjustment that would poison a backtest.
func Validate(bars map[string][]Bar) []string {
	var bad []string
	for sym, bs := range bars {
		for _, b := range bs {
			if b.Open <= 0 || b.High <= 0 || b.Low <= 0 || b.Close <= 0 || b.Low > b.High {
				bad = append(bad, fmt.Sprintf("%s on %s (o %.4f h %.4f l %.4f c %.4f)", sym, b.Date, b.Open, b.High, b.Low, b.Close))
				break
			}
		}
	}
	sort.Strings(bad)
	return bad
}
