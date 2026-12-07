package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/report"
)

var eastern = report.Eastern

// Live market data shapes used by the dashboard (fields we read only).

type quote struct {
	Symbol  string     `json:"symbol"`
	Price   report.Num `json:"price"`
	Prev    report.Num `json:"prev_close"`
	Change  float64    `json:"change_pct"`
	AsOf    string     `json:"as_of"`
	IsIndex bool       `json:"is_index"`
}

// Strip returns live index levels and followed-ticker prices.
func (s *Server) strip(ctx context.Context) ([]quote, error) {
	var out []quote
	idx, err := s.indexQuotes(ctx)
	if err != nil {
		return nil, err
	}
	out = append(out, idx...)
	if len(s.watch) > 0 {
		eq, err := s.equityQuotes(ctx, s.watch)
		if err != nil {
			return nil, err
		}
		out = append(out, eq...)
	}
	return out, nil
}

var stripIndexes = []string{"SPX", "NDX", "DJX", "VIX"}

func (s *Server) indexQuotes(ctx context.Context) ([]quote, error) {
	var ix struct {
		Data struct {
			Indexes []struct{ ID, Symbol string } `json:"indexes"`
		} `json:"data"`
	}
	if err := s.call(ctx, "get_indexes", map[string]any{"symbols": strings.Join(stripIndexes, ",")}, ttlDay, &ix); err != nil {
		return nil, err
	}
	var ids []string
	for _, i := range ix.Data.Indexes {
		ids = append(ids, i.ID)
	}
	var q struct {
		Data struct {
			Quotes []struct {
				Symbol         string     `json:"symbol"`
				Value          report.Num `json:"value"`
				VenueTimestamp string     `json:"venue_timestamp"`
			} `json:"quotes"`
		} `json:"data"`
	}
	if err := s.call(ctx, "get_index_quotes", map[string]any{"symbols": stripIndexes}, ttlQuote, &q); err != nil {
		return nil, err
	}
	today := time.Now().In(eastern)
	var h struct {
		Data struct {
			Results []struct {
				Symbol string `json:"symbol"`
				Bars   []struct {
					BeginsAt     string     `json:"begins_at"`
					Close        report.Num `json:"close_value"`
					Interpolated bool       `json:"interpolated"`
				} `json:"bars"`
			} `json:"results"`
		} `json:"data"`
	}
	if err := s.call(ctx, "get_index_historicals", map[string]any{
		"instrument_ids": ids, "interval": "day",
		"start_time": today.AddDate(0, 0, -14).Format("2006-01-02"),
	}, untilClose, &h); err != nil {
		return nil, err
	}
	var out []quote
	for _, sym := range stripIndexes {
		for _, x := range q.Data.Quotes {
			if x.Symbol != sym || !x.Value.OK {
				continue
			}
			qd := etDate(x.VenueTimestamp)
			prev := report.Num{}
			for _, r := range h.Data.Results {
				if r.Symbol != sym {
					continue
				}
				best := ""
				for _, b := range r.Bars {
					d := b.BeginsAt[:min(10, len(b.BeginsAt))]
					if !b.Interpolated && b.Close.OK && d < qd && d > best {
						best, prev = d, b.Close
					}
				}
			}
			qt := quote{Symbol: sym, Price: x.Value, Prev: prev, AsOf: x.VenueTimestamp, IsIndex: true}
			if prev.OK && prev.V != 0 {
				qt.Change = (x.Value.V - prev.V) / prev.V * 100
			}
			out = append(out, qt)
		}
	}
	return out, nil
}

func (s *Server) equityQuotes(ctx context.Context, syms []string) ([]quote, error) {
	var q struct {
		Data struct {
			Results []struct {
				Symbol string `json:"symbol"`
				Quote  struct {
					Last      report.Num `json:"last_trade_price"`
					Prev      report.Num `json:"adjusted_previous_close"`
					Close     report.Num `json:"previous_close"`
					CloseDate string     `json:"previous_close_date"`
					Time      string     `json:"venue_last_trade_time"`
				} `json:"quote"`
			} `json:"results"`
		} `json:"data"`
	}
	if err := s.call(ctx, "get_equity_quotes", map[string]any{"symbols": syms}, ttlQuote, &q); err != nil {
		return nil, err
	}
	var out []quote
	rolled := map[string]string{} // symbol -> its session date
	for _, r := range q.Data.Results {
		qt := quote{Symbol: r.Symbol, Price: r.Quote.Last, Prev: r.Quote.Prev, AsOf: r.Quote.Time}
		// Between sessions Robinhood rolls previous_close forward to the
		// last session's own close. Then the quote's "previous close" is
		// today's close, so show that settled close and compare it with the
		// session before (from daily bars) instead.
		if session := etDate(r.Quote.Time); session != "" && r.Quote.CloseDate == session && r.Quote.Close.OK {
			qt.Price, qt.Prev = r.Quote.Close, report.Num{}
			rolled[r.Symbol] = session
		}
		out = append(out, qt)
	}
	if len(rolled) > 0 {
		prev, err := s.closesBefore(ctx, rolled)
		if err != nil {
			return nil, err
		}
		for i := range out {
			if p, ok := prev[out[i].Symbol]; ok && !out[i].Prev.OK {
				out[i].Prev = p
			}
		}
	}
	for i := range out {
		if out[i].Price.OK && out[i].Prev.OK && out[i].Prev.V != 0 {
			out[i].Change = (out[i].Price.V - out[i].Prev.V) / out[i].Prev.V * 100
		}
	}
	return out, nil
}

// closesBefore returns each symbol's last official daily close before its
// session date.
func (s *Server) closesBefore(ctx context.Context, sessions map[string]string) (map[string]report.Num, error) {
	var syms []string
	earliest := ""
	for sym, d := range sessions {
		syms = append(syms, sym)
		if earliest == "" || d < earliest {
			earliest = d
		}
	}
	sort.Strings(syms) // stable cache key
	d, err := time.ParseInLocation("2006-01-02", earliest, eastern)
	if err != nil {
		return nil, err
	}
	var h struct {
		Data struct {
			Results []struct {
				Symbol string `json:"symbol"`
				Bars   []struct {
					BeginsAt     string     `json:"begins_at"`
					Close        report.Num `json:"close_price"`
					Interpolated bool       `json:"interpolated"`
				} `json:"bars"`
			} `json:"results"`
		} `json:"data"`
	}
	if err := s.call(ctx, "get_equity_historicals", map[string]any{
		"symbols": syms, "interval": "day", "start_time": d.AddDate(0, 0, -14).Format("2006-01-02"),
	}, untilClose, &h); err != nil {
		return nil, err
	}
	out := map[string]report.Num{}
	for _, r := range h.Data.Results {
		best := ""
		for _, b := range r.Bars {
			bd := b.BeginsAt[:min(10, len(b.BeginsAt))]
			if !b.Interpolated && b.Close.OK && bd < sessions[r.Symbol] && bd > best {
				best, out[r.Symbol] = bd, b.Close
			}
		}
	}
	return out, nil
}

// candle is one Lightweight Charts bar.
type candle struct {
	Time   string  `json:"time"`
	Open   float64 `json:"open"`
	High   float64 `json:"high"`
	Low    float64 `json:"low"`
	Close  float64 `json:"close"`
	Volume float64 `json:"volume"`
}

var ranges = map[string]int{"1M": 31, "3M": 92, "1Y": 366}

func (s *Server) candles(ctx context.Context, sym, rng string) ([]candle, error) {
	days, ok := ranges[rng]
	if !ok {
		return nil, fmt.Errorf("unknown range %q", rng)
	}
	start := time.Now().In(eastern).AddDate(0, 0, -days).Format("2006-01-02")
	var h struct {
		Data struct {
			Results []struct {
				Bars []struct {
					BeginsAt     string     `json:"begins_at"`
					Open         report.Num `json:"open_price"`
					High         report.Num `json:"high_price"`
					Low          report.Num `json:"low_price"`
					Close        report.Num `json:"close_price"`
					Volume       float64    `json:"volume"`
					Interpolated bool       `json:"interpolated"`
				} `json:"bars"`
			} `json:"results"`
		} `json:"data"`
	}
	if err := s.call(ctx, "get_equity_historicals", map[string]any{
		"symbols": []string{sym}, "interval": "day", "start_time": start,
	}, untilClose, &h); err != nil {
		return nil, err
	}
	var out []candle
	for _, r := range h.Data.Results {
		for _, b := range r.Bars {
			if b.Interpolated || !b.Close.OK {
				continue
			}
			out = append(out, candle{b.BeginsAt[:10], b.Open.V, b.High.V, b.Low.V, b.Close.V, b.Volume})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time < out[j].Time })
	return out, nil
}

// tickerInfo is everything on the ticker detail page except the chart.
type tickerInfo struct {
	Symbol   string
	Name     string
	Quote    *quote
	Fund     fundamentals
	Range    report.Num // 0-100 position in 52-week range
	Ratings  *ratings
	Upside   report.Num
	RSI      report.Num
	MACD     *macd
	Earnings []earning
	Errors   []string
}

type fundamentals struct {
	OK            bool
	High52, Low52 report.Num
	PE, PB        report.Num
	MarketCap     report.Num
	DividendYield report.Num
	AvgVolume     report.Num
	Sector        string
	Industry      string
	Description   string
}

type ratings struct {
	Buy, Hold, Sell int
	Mean, Low, High report.Num
}

func (r ratings) Total() int { return r.Buy + r.Hold + r.Sell }

type macd struct {
	MACD, Signal, Histogram float64
}

type earning struct {
	Label    string
	Date     string
	Estimate report.Num
	Actual   report.Num
}

func (e earning) Beat() bool { return e.Actual.OK && e.Estimate.OK && e.Actual.V >= e.Estimate.V }

func (e earning) SurprisePct() report.Num {
	if !e.Actual.OK || !e.Estimate.OK || e.Estimate.V == 0 {
		return report.Num{}
	}
	return report.Num{V: (e.Actual.V - e.Estimate.V) / abs(e.Estimate.V) * 100, OK: true}
}

func (s *Server) tickerInfo(ctx context.Context, sym string) (*tickerInfo, error) {
	t := &tickerInfo{Symbol: sym}
	note := func(what string, err error) {
		if err == ErrLoginNeeded {
			return
		}
		t.Errors = append(t.Errors, fmt.Sprintf("%s unavailable: %v", what, err))
	}

	qs, err := s.equityQuotes(ctx, []string{sym})
	if err == ErrLoginNeeded {
		return nil, err
	}
	if err != nil {
		note("Quote", err)
	} else if len(qs) > 0 {
		t.Quote = &qs[0]
	}

	var sr struct {
		Data struct {
			Results []struct {
				Symbol     string `json:"symbol"`
				SimpleName string `json:"simple_name"`
				Name       string `json:"name"`
			} `json:"results"`
		} `json:"data"`
	}
	if err := s.call(ctx, "search", map[string]any{"query": sym, "limit": 5}, ttlDay, &sr); err == nil {
		for _, r := range sr.Data.Results {
			if r.Symbol == sym {
				t.Name = r.SimpleName
				if t.Name == "" {
					t.Name = r.Name
				}
			}
		}
	}

	var fr struct {
		Data struct {
			Results []struct {
				High52        report.Num `json:"high_52_weeks"`
				Low52         report.Num `json:"low_52_weeks"`
				PE            report.Num `json:"pe_ratio"`
				PB            report.Num `json:"pb_ratio"`
				MarketCap     report.Num `json:"market_cap"`
				DividendYield report.Num `json:"dividend_yield"`
				AvgVolume     report.Num `json:"average_volume_30_days"`
				Sector        string     `json:"sector"`
				Industry      string     `json:"industry"`
				Description   string     `json:"description"`
			} `json:"results"`
		} `json:"data"`
	}
	if err := s.call(ctx, "get_equity_fundamentals", map[string]any{"symbols": []string{sym}}, ttlDay, &fr); err != nil {
		note("Fundamentals", err)
	} else if len(fr.Data.Results) > 0 {
		r := fr.Data.Results[0]
		t.Fund = fundamentals{true, r.High52, r.Low52, r.PE, r.PB, r.MarketCap, r.DividendYield, r.AvgVolume, r.Sector, r.Industry, r.Description}
		if t.Quote != nil && r.High52.OK && r.Low52.OK && r.High52.V > r.Low52.V {
			pos := (t.Quote.Price.V - r.Low52.V) / (r.High52.V - r.Low52.V) * 100
			t.Range = report.Num{V: max(0, min(100, pos)), OK: true}
		}
	}

	var rr struct {
		Data struct {
			Results []struct {
				Ratings *struct {
					Mean report.Num `json:"mean_price_target"`
					Low  report.Num `json:"low_price_target"`
					High report.Num `json:"high_price_target"`
					Buy  int        `json:"num_buy_ratings"`
					Hold int        `json:"num_hold_ratings"`
					Sell int        `json:"num_sell_ratings"`
				} `json:"ratings"`
			} `json:"results"`
		} `json:"data"`
	}
	if err := s.call(ctx, "get_equity_analyst_ratings", map[string]any{"symbols": []string{sym}}, ttlDay, &rr); err != nil {
		note("Analyst ratings", err)
	} else if len(rr.Data.Results) > 0 && rr.Data.Results[0].Ratings != nil {
		x := rr.Data.Results[0].Ratings
		t.Ratings = &ratings{x.Buy, x.Hold, x.Sell, x.Mean, x.Low, x.High}
		if x.Mean.OK && t.Quote != nil && t.Quote.Price.V > 0 {
			t.Upside = report.Num{V: (x.Mean.V - t.Quote.Price.V) / t.Quote.Price.V * 100, OK: true}
		}
	}

	start := time.Now().In(eastern).AddDate(0, -8, 0).Format("2006-01-02")
	var ind struct {
		Data struct {
			Results []struct {
				Indicators []struct {
					Series []struct {
						Value     report.Num `json:"value"`
						MACD      report.Num `json:"macd"`
						Signal    report.Num `json:"signal"`
						Histogram report.Num `json:"histogram"`
					} `json:"series"`
				} `json:"indicators"`
			} `json:"results"`
		} `json:"data"`
	}
	last := func() (report.Num, report.Num, report.Num, report.Num, bool) {
		if len(ind.Data.Results) == 0 || len(ind.Data.Results[0].Indicators) == 0 {
			return report.Num{}, report.Num{}, report.Num{}, report.Num{}, false
		}
		s := ind.Data.Results[0].Indicators[0].Series
		if len(s) == 0 {
			return report.Num{}, report.Num{}, report.Num{}, report.Num{}, false
		}
		v := s[len(s)-1]
		return v.Value, v.MACD, v.Signal, v.Histogram, true
	}
	if err := s.call(ctx, "get_equity_technical_indicators", map[string]any{
		"symbols": []string{sym}, "type": "rsi", "interval": "day", "output": "latest", "start_time": start,
	}, untilClose, &ind); err != nil {
		note("RSI", err)
	} else if v, _, _, _, ok := last(); ok {
		t.RSI = v
	}
	ind.Data.Results = nil
	if err := s.call(ctx, "get_equity_technical_indicators", map[string]any{
		"symbols": []string{sym}, "type": "macd", "interval": "day", "output": "latest", "start_time": start,
	}, untilClose, &ind); err != nil {
		note("MACD", err)
	} else if _, m, sg, hg, ok := last(); ok && m.OK && sg.OK && hg.OK {
		t.MACD = &macd{m.V, sg.V, hg.V}
	}

	var er struct {
		Data struct {
			Results []struct {
				Year    int `json:"year"`
				Quarter int `json:"quarter"`
				EPS     struct {
					Estimate report.Num `json:"estimate"`
					Actual   report.Num `json:"actual"`
				} `json:"eps"`
				Report struct {
					Date string `json:"date"`
				} `json:"report"`
			} `json:"results"`
		} `json:"data"`
	}
	if err := s.call(ctx, "get_earnings_results", map[string]any{"symbol": sym}, ttlDay, &er); err != nil {
		note("Earnings history", err)
	} else {
		for i := len(er.Data.Results) - 1; i >= 0; i-- { // newest first
			r := er.Data.Results[i]
			t.Earnings = append(t.Earnings, earning{
				Label: fmt.Sprintf("FY%d Q%d", r.Year, r.Quarter), Date: r.Report.Date,
				Estimate: r.EPS.Estimate, Actual: r.EPS.Actual,
			})
		}
	}
	return t, nil
}

type searchResult struct{ Symbol, Name string }

func (s *Server) search(ctx context.Context, q string) ([]searchResult, error) {
	var sr struct {
		Data struct {
			Results []struct {
				Symbol     string `json:"symbol"`
				SimpleName string `json:"simple_name"`
				Name       string `json:"name"`
			} `json:"results"`
		} `json:"data"`
	}
	if err := s.call(ctx, "search", map[string]any{"query": q, "limit": 10}, ttlDay, &sr); err != nil {
		return nil, err
	}
	var out []searchResult
	for _, r := range sr.Data.Results {
		name := r.SimpleName
		if name == "" {
			name = r.Name
		}
		out = append(out, searchResult{r.Symbol, name})
	}
	return out, nil
}

func (s *Server) call(ctx context.Context, tool string, args map[string]any, ttl time.Duration, out any) error {
	raw, err := s.live.Call(ctx, tool, args, ttl)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func etDate(ts string) string {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return ""
	}
	return t.In(eastern).Format("2006-01-02")
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
