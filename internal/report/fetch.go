package report

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// Caller makes one read-only tool call. rhmcp.Client satisfies it; every call
// it makes is checked by the guard.
type Caller interface {
	Call(ctx context.Context, tool string, args map[string]any) (json.RawMessage, error)
}

// ErrNoSession means the requested date had no trading session (weekend,
// holiday, or not finished yet).
var ErrNoSession = errors.New("report: no trading session on that date")

// Fetcher gathers data for one report. Raw holds every raw response by a
// short name so it can be saved next to the report for traceability.
type Fetcher struct {
	C   Caller
	Now func() time.Time
	Raw map[string]json.RawMessage
}

// NewFetcher returns a Fetcher using the real clock.
func NewFetcher(c Caller) *Fetcher {
	return &Fetcher{C: c, Now: time.Now, Raw: map[string]json.RawMessage{}}
}

func (f *Fetcher) call(ctx context.Context, name, tool string, args map[string]any, out any) error {
	raw, err := f.C.Call(ctx, tool, args)
	if err != nil {
		return err
	}
	f.Raw[name] = raw
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("report: decode %s: %w", tool, err)
	}
	return nil
}

// Sessions returns the latest session date (from SPY's last regular trade)
// and the session dates of roughly the last three weeks, ascending.
func (f *Fetcher) Sessions(ctx context.Context) (latest string, sessions []string, err error) {
	var q quotesResp
	if err := f.call(ctx, "sessions_spy_quote", "get_equity_quotes", map[string]any{"symbols": []string{"SPY"}}, &q); err != nil {
		return "", nil, err
	}
	if len(q.Data.Results) == 0 {
		return "", nil, errors.New("report: no SPY quote")
	}
	latest, ok := etDate(q.Data.Results[0].Quote.VenueLastTradeTime)
	if !ok {
		return "", nil, fmt.Errorf("report: bad SPY trade time %q", q.Data.Results[0].Quote.VenueLastTradeTime)
	}
	today := f.Now().In(Eastern).Format(dateLayout)
	var h historicalsResp
	err = f.call(ctx, "sessions_spy_bars", "get_equity_historicals", map[string]any{
		"symbols": []string{"SPY"}, "interval": "day",
		"start_time": addDays(today, -21), "end_time": addDays(today, 1),
	}, &h)
	if err != nil {
		return "", nil, err
	}
	if len(h.Data.Results) > 0 {
		sessions = sessionDates(h.Data.Results[0].Bars)
	}
	if !slices.Contains(sessions, latest) {
		sessions = append(sessions, latest)
		sort.Strings(sessions)
	}
	return latest, sessions, nil
}

// Fetch gathers and computes everything for date ("" = latest session).
func (f *Fetcher) Fetch(ctx context.Context, date string, watch []string) (*Data, error) {
	latest, sessions, err := f.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	if date == "" {
		date = latest
	}
	d := &Data{
		Date:        date,
		NextSession: nextWeekday(date),
		GeneratedAt: f.Now().In(Eastern).Format(time.RFC3339),
	}
	switch {
	case date == latest:
		d.Mode = "live"
	case slices.Contains(sessions, date):
		d.Mode = "historical"
		d.Notes = append(d.Notes, "Catch-up report written after the fact: prices are daily closes; 52-week ranges, analyst targets, and the earnings list are as of the generation date.")
	default:
		return nil, fmt.Errorf("%w: %s", ErrNoSession, date)
	}

	if err := f.indexes(ctx, d); err != nil {
		return nil, err
	}
	var symbols []string
	names := map[string]string{}
	for _, e := range broadETFs {
		symbols = append(symbols, e.Symbol)
		names[e.Symbol] = e.Name
	}
	for _, e := range sectorETFs {
		symbols = append(symbols, e.Symbol)
		names[e.Symbol] = e.Name
	}
	for _, s := range watch {
		if _, dup := names[s]; !dup {
			symbols = append(symbols, s)
			names[s] = ""
		}
	}
	moves, err := f.moves(ctx, d, "equities", symbols, names)
	if err != nil {
		return nil, err
	}
	for _, e := range broadETFs {
		if m, ok := moves[e.Symbol]; ok {
			d.Broad = append(d.Broad, m)
		}
	}
	for _, e := range sectorETFs {
		if m, ok := moves[e.Symbol]; ok {
			d.Sectors = append(d.Sectors, m)
		}
	}
	sort.SliceStable(d.Sectors, func(i, j int) bool { return d.Sectors[i].ChangePct > d.Sectors[j].ChangePct })

	f.tickers(ctx, d, watch, moves)
	if d.Mode == "live" {
		f.movers(ctx, d)
	}
	f.earnings(ctx, d, watch)
	return d, nil
}

// indexes fills SPX/NDX/DJX/VIX. Missing ones become notes, not failures.
func (f *Fetcher) indexes(ctx context.Context, d *Data) error {
	var ix indexesResp
	if err := f.call(ctx, "indexes", "get_indexes", map[string]any{"symbols": strings.Join(indexOrder, ",")}, &ix); err != nil {
		return err
	}
	for _, r := range ix.Data.Restricted {
		d.Notes = append(d.Notes, fmt.Sprintf("%s unavailable: %s", r.Symbol, r.Message))
	}
	ids := map[string]string{}
	var idList []string
	for _, i := range ix.Data.Indexes {
		ids[i.Symbol] = i.ID
		idList = append(idList, i.ID)
	}
	if len(idList) == 0 {
		d.Notes = append(d.Notes, "No index data returned.")
		return nil
	}
	var h historicalsResp
	if err := f.call(ctx, "index_bars", "get_index_historicals", map[string]any{
		"instrument_ids": idList, "interval": "day",
		"start_time": addDays(d.Date, -21), "end_time": addDays(d.Date, 1),
	}, &h); err != nil {
		return err
	}
	bars := map[string][]bar{}
	for _, r := range h.Data.Results {
		bars[r.Symbol] = r.Bars
	}
	live := map[string]float64{}
	if d.Mode == "live" {
		var q indexQuotesResp
		if err := f.call(ctx, "index_quotes", "get_index_quotes", map[string]any{"symbols": indexOrder}, &q); err != nil {
			return err
		}
		for _, x := range q.Data.Quotes {
			if x.Value.OK {
				live[x.Symbol] = x.Value.V
			}
		}
	}
	for _, sym := range indexOrder {
		if _, ok := ids[sym]; !ok {
			continue
		}
		prev, okPrev := closeBefore(bars[sym], d.Date)
		var price float64
		okPrice := false
		if d.Mode == "live" {
			price, okPrice = live[sym]
		} else {
			price, okPrice = closeOn(bars[sym], d.Date)
		}
		if !okPrev || !okPrice {
			d.Notes = append(d.Notes, fmt.Sprintf("Could not compute %s's daily change.", sym))
			continue
		}
		d.Indexes = append(d.Indexes, newMove(sym, indexNames[sym], price, prev))
	}
	return nil
}

// moves computes daily moves for equities: quotes in live mode, daily bars
// for historical dates.
func (f *Fetcher) moves(ctx context.Context, d *Data, label string, symbols []string, names map[string]string) (map[string]Move, error) {
	out := map[string]Move{}
	if d.Mode == "live" {
		// Some hours after the close Robinhood rolls previous_close forward
		// to the session's own close (previous_close_date == d.Date), so
		// adjusted_previous_close no longer means the day before. Take the
		// settled close as the price and the prior close from daily bars.
		rolled := map[string]float64{}
		var rolledSyms []string
		for i, chunk := range chunks(symbols, 20) {
			var q quotesResp
			if err := f.call(ctx, fmt.Sprintf("%s_quotes_%d", label, i), "get_equity_quotes", map[string]any{"symbols": chunk}, &q); err != nil {
				return nil, err
			}
			for _, r := range q.Data.Results {
				if r.Quote.State != "active" || !r.Quote.HasTraded {
					d.Notes = append(d.Notes, fmt.Sprintf("%s is not actively trading (state %q).", r.Symbol, r.Quote.State))
					continue
				}
				if r.Quote.PreviousCloseDate >= d.Date && r.Quote.PreviousClose.OK {
					rolled[r.Symbol] = r.Quote.PreviousClose.V
					rolledSyms = append(rolledSyms, r.Symbol)
					continue
				}
				if r.Quote.LastTradePrice.OK && r.Quote.AdjustedPreviousClose.OK {
					out[r.Symbol] = newMove(r.Symbol, names[r.Symbol], r.Quote.LastTradePrice.V, r.Quote.AdjustedPreviousClose.V)
				}
			}
		}
		if len(rolledSyms) > 0 {
			if err := f.barMoves(ctx, d, label+"_rolled", rolledSyms, names, rolled, out); err != nil {
				return nil, err
			}
		}
	} else if err := f.barMoves(ctx, d, label, symbols, names, nil, out); err != nil {
		return nil, err
	}
	for _, s := range symbols {
		if _, ok := out[s]; !ok {
			d.Notes = append(d.Notes, fmt.Sprintf("No price data for %s.", s))
		}
	}
	return out, nil
}

// barMoves adds moves computed from daily bars: the close before d.Date
// against price[sym] if given, else the bar close on d.Date.
func (f *Fetcher) barMoves(ctx context.Context, d *Data, label string, symbols []string, names map[string]string, price map[string]float64, out map[string]Move) error {
	for i, chunk := range chunks(symbols, 75) {
		var h historicalsResp
		if err := f.call(ctx, fmt.Sprintf("%s_bars_%d", label, i), "get_equity_historicals", map[string]any{
			"symbols": chunk, "interval": "day",
			"start_time": addDays(d.Date, -21), "end_time": addDays(d.Date, 1),
		}, &h); err != nil {
			return err
		}
		for _, r := range h.Data.Results {
			p, ok1 := price[r.Symbol]
			if price == nil {
				p, ok1 = closeOn(r.Bars, d.Date)
			}
			prev, ok2 := closeBefore(r.Bars, d.Date)
			if ok1 && ok2 {
				out[r.Symbol] = newMove(r.Symbol, names[r.Symbol], p, prev)
			}
		}
	}
	return nil
}

// lastOnOrBefore returns the last bar that begins on or before date
// (YYYY-MM-DD). Its own date can be earlier when date's bar isn't out yet.
func lastOnOrBefore(s []seriesPoint, date string) (seriesPoint, bool) {
	for i := len(s) - 1; i >= 0; i-- {
		if len(s[i].BeginsAt) >= 10 && s[i].BeginsAt[:10] <= date {
			return s[i], true
		}
	}
	return seriesPoint{}, false
}

// staleRSINote says which tickers show an earlier session's RSI, or returns
// "" if none do. Robinhood can publish the day's bar hours after the close.
func staleRSINote(stale []string, date string) string {
	if len(stale) == 0 {
		return ""
	}
	return fmt.Sprintf("RSI for %s was not published yet when this report was generated, so the table shows an earlier session's value: %s.",
		date, strings.Join(stale, ", "))
}

// tickers adds fundamentals, RSI, and analyst views for followed symbols.
// Each enrichment is best-effort.
func (f *Fetcher) tickers(ctx context.Context, d *Data, watch []string, moves map[string]Move) {
	if len(watch) == 0 {
		return
	}
	byS := map[string]*Ticker{}
	for _, s := range watch {
		m, ok := moves[s]
		if !ok {
			continue
		}
		d.Tickers = append(d.Tickers, Ticker{Move: m})
	}
	for i := range d.Tickers {
		byS[d.Tickers[i].Symbol] = &d.Tickers[i]
	}

	for i, chunk := range chunks(watch, 20) {
		var fr fundamentalsResp
		if err := f.call(ctx, fmt.Sprintf("fundamentals_%d", i), "get_equity_fundamentals", map[string]any{"symbols": chunk}, &fr); err != nil {
			d.Notes = append(d.Notes, "Fundamentals unavailable: "+err.Error())
			break
		}
		for _, r := range fr.Data.Results {
			t := byS[r.Symbol]
			if t == nil {
				continue
			}
			t.High52, t.Low52, t.PE, t.MarketCap = r.High52, r.Low52, r.PE, r.MarketCap
			t.Sector, t.Industry = r.Sector, r.Industry
			if r.High52.OK && r.Low52.OK && r.High52.V > r.Low52.V {
				pos := (t.Price - r.Low52.V) / (r.High52.V - r.Low52.V) * 100
				t.RangePct = Num{V: math.Max(0, math.Min(100, pos)), OK: true}
			}
		}
	}

	var stale []string
	for i, chunk := range chunks(watch, 10) {
		var ir indicatorsResp
		if err := f.call(ctx, fmt.Sprintf("rsi_%d", i), "get_equity_technical_indicators", map[string]any{
			"symbols": chunk, "type": "rsi", "interval": "day", "output": "latest",
			// end_time includes the bar that begins on it, so date+1 would
			// return the next session's RSI in catch-up reports.
			"start_time": addDays(d.Date, -150), "end_time": d.Date,
		}, &ir); err != nil {
			d.Notes = append(d.Notes, "RSI unavailable: "+err.Error())
			break
		}
		for _, r := range ir.Data.Results {
			t := byS[r.Symbol]
			if t == nil || len(r.Indicators) == 0 {
				continue
			}
			if p, ok := lastOnOrBefore(r.Indicators[0].Series, d.Date); ok {
				t.RSI14 = p.Value
				if bar := p.BeginsAt[:10]; bar < d.Date && p.Value.OK {
					stale = append(stale, r.Symbol+" ("+bar+")")
				}
			}
		}
	}
	if n := staleRSINote(stale, d.Date); n != "" {
		d.Notes = append(d.Notes, n)
	}

	var rr ratingsResp
	if err := f.call(ctx, "analyst_ratings", "get_equity_analyst_ratings", map[string]any{"symbols": watch}, &rr); err != nil {
		d.Notes = append(d.Notes, "Analyst ratings unavailable: "+err.Error())
		return
	}
	for _, r := range rr.Data.Results {
		t := byS[r.Symbol]
		if t == nil || r.Ratings == nil {
			continue
		}
		t.HasAnalysts = true
		t.Buy, t.Hold, t.Sell = r.Ratings.Buy, r.Ratings.Hold, r.Ratings.Sell
		t.TargetMean = r.Ratings.MeanTarget
		if r.Ratings.MeanTarget.OK && t.Price > 0 {
			t.UpsidePct = Num{V: (r.Ratings.MeanTarget.V - t.Price) / t.Price * 100, OK: true}
		}
	}
}

// movers reads Robinhood's curated "Daily movers" list and quotes it.
func (f *Fetcher) movers(ctx context.Context, d *Data) {
	var pl popularListsResp
	if err := f.call(ctx, "popular_lists", "get_popular_watchlists", nil, &pl); err != nil {
		d.Notes = append(d.Notes, "Movers list unavailable: "+err.Error())
		return
	}
	id := ""
	for _, l := range pl.Data.Lists {
		if strings.EqualFold(l.DisplayName, "Daily movers") {
			id = l.ID
		}
	}
	if id == "" {
		d.Notes = append(d.Notes, `Robinhood's "Daily movers" list was not found.`)
		return
	}
	var items watchlistItemsResp
	if err := f.call(ctx, "movers_items", "get_watchlist_items", map[string]any{"list_id": id}, &items); err != nil {
		d.Notes = append(d.Notes, "Movers list unavailable: "+err.Error())
		return
	}
	var syms []string
	for _, it := range items.Data.Items {
		if it.ObjectType == "instrument" && it.Symbol != "" && len(syms) < 20 {
			syms = append(syms, it.Symbol)
		}
	}
	moves, err := f.moves(ctx, d, "movers", syms, map[string]string{})
	if err != nil {
		d.Notes = append(d.Notes, "Movers quotes unavailable: "+err.Error())
		return
	}
	skipped := 0
	for _, s := range syms {
		m, ok := moves[s]
		if !ok {
			continue
		}
		if m.Price < minMoverPrice {
			skipped++
			continue
		}
		d.Movers = append(d.Movers, m)
	}
	if skipped > 0 {
		d.Notes = append(d.Notes, fmt.Sprintf("Left out %d mover(s) priced under $%.0f (penny stocks swing wildly on little news).", skipped, minMoverPrice))
	}
	sort.SliceStable(d.Movers, func(i, j int) bool {
		return math.Abs(d.Movers[i].ChangePct) > math.Abs(d.Movers[j].ChangePct)
	})
	if len(d.Movers) > 10 {
		d.Movers = d.Movers[:10]
	}
}

// minMoverPrice filters penny stocks out of the movers table.
const minMoverPrice = 1.0

// maxOtherEarnings caps large-cap names that are not followed.
const maxOtherEarnings = 12

// earnings lists large-cap reports after today's close and on the next
// session, plus followed tickers reporting within a week.
func (f *Fetcher) earnings(ctx context.Context, d *Data, watch []string) {
	seen := map[string]bool{}
	add := func(e Earning) {
		k := e.Symbol + e.Date
		if !seen[k] {
			seen[k] = true
			d.Earnings = append(d.Earnings, e)
		}
	}
	followed := map[string]bool{}
	for _, s := range watch {
		followed[s] = true
	}
	if len(watch) > 0 {
		var er earningsResp
		if err := f.call(ctx, "earnings_followed", "get_earnings_calendar", map[string]any{
			"symbols": watch, "start_date": d.NextSession, "days": 7,
		}, &er); err != nil {
			d.Notes = append(d.Notes, "Earnings for followed tickers unavailable: "+err.Error())
		} else {
			for _, r := range er.Data.Results {
				if !r.EPS.Actual.OK {
					add(Earning{r.Symbol, r.Report.Date, r.Report.Timing, r.EPS.Estimate, r.Report.Verified, true})
				}
			}
		}
	}
	var er earningsResp
	if err := f.call(ctx, "earnings_large_caps", "get_earnings_calendar", map[string]any{
		"start_date": d.Date, "end_date": d.NextSession, "filter": "high_market_cap",
	}, &er); err != nil {
		d.Notes = append(d.Notes, "Earnings calendar unavailable: "+err.Error())
		return
	}
	others := 0
	for _, r := range er.Data.Results {
		afterClose := r.Report.Date == d.Date && r.Report.Timing == "pm"
		if !afterClose && r.Report.Date != d.NextSession {
			continue
		}
		if !followed[r.Symbol] {
			if others >= maxOtherEarnings {
				continue
			}
			others++
		}
		add(Earning{r.Symbol, r.Report.Date, r.Report.Timing, r.EPS.Estimate, r.Report.Verified, followed[r.Symbol]})
	}
	sort.SliceStable(d.Earnings, func(i, j int) bool {
		a, b := d.Earnings[i], d.Earnings[j]
		if a.Followed != b.Followed {
			return a.Followed
		}
		if a.Date != b.Date {
			return a.Date < b.Date
		}
		return a.Symbol < b.Symbol
	})
}

func chunks(s []string, n int) [][]string {
	var out [][]string
	for len(s) > 0 {
		k := min(n, len(s))
		out = append(out, s[:k])
		s = s[k:]
	}
	return out
}
