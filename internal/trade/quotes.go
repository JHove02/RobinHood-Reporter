package trade

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/market"
)

// Quote is one live quote from get_equity_quotes.
type Quote struct {
	Symbol        string    `json:"symbol"`
	Bid           float64   `json:"bid"`
	Ask           float64   `json:"ask"`
	Last          float64   `json:"last"` // last regular-hours trade
	PrevClose     float64   `json:"prev_close"`
	PrevCloseDate string    `json:"prev_close_date"`
	BidTime       time.Time `json:"bid_time"`
	AskTime       time.Time `json:"ask_time"`
	LastTime      time.Time `json:"last_time"`
	State         string    `json:"state"`
}

// Spread is the bid-ask spread as a fraction of the midpoint.
func (q Quote) Spread() float64 {
	mid := (q.Bid + q.Ask) / 2
	if mid <= 0 {
		return 1
	}
	return (q.Ask - q.Bid) / mid
}

// Tradeable says whether a market order may be sent on this quote at now:
// a live, fresh, tight quote.
func (q Quote) Tradeable(now time.Time) error {
	if q.State != "active" {
		return fmt.Errorf("%s quote state is %q", q.Symbol, q.State)
	}
	if q.Bid <= 0 || q.Ask <= 0 || q.Ask < q.Bid {
		return fmt.Errorf("%s has no valid bid/ask (%.2f/%.2f)", q.Symbol, q.Bid, q.Ask)
	}
	oldest := q.BidTime
	if q.AskTime.Before(oldest) {
		oldest = q.AskTime
	}
	if age := now.Sub(oldest); age > MaxQuoteAge {
		return fmt.Errorf("%s quote is %s old (limit %s)", q.Symbol, age.Round(time.Second), MaxQuoteAge)
	}
	if s := q.Spread(); s > MaxSpread {
		return fmt.Errorf("%s spread is %.2f%% (limit %.2f%%)", q.Symbol, s*100, MaxSpread*100)
	}
	return nil
}

// FetchQuotes gets quotes for symbols, 50 per call.
func FetchQuotes(ctx context.Context, c market.Caller, symbols []string) (map[string]Quote, error) {
	out := map[string]Quote{}
	for i := 0; i < len(symbols); i += 50 {
		part := symbols[i:min(i+50, len(symbols))]
		raw, err := c.Call(ctx, "get_equity_quotes", map[string]any{"symbols": part})
		if err != nil {
			return nil, err
		}
		got, err := parseQuotes(raw)
		if err != nil {
			return nil, err
		}
		maps.Copy(out, got)
	}
	return out, nil
}

func parseQuotes(raw []byte) (map[string]Quote, error) {
	var resp struct {
		Data struct {
			Results []struct {
				Symbol string `json:"symbol"`
				Quote  struct {
					Ask           string `json:"ask_price"`
					Bid           string `json:"bid_price"`
					Last          string `json:"last_trade_price"`
					PrevClose     string `json:"previous_close"`
					PrevCloseDate string `json:"previous_close_date"`
					State         string `json:"state"`
					AskTime       string `json:"venue_ask_time"`
					BidTime       string `json:"venue_bid_time"`
					LastTime      string `json:"venue_last_trade_time"`
				} `json:"quote"`
			} `json:"results"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("trade: quotes: %w", err)
	}
	out := map[string]Quote{}
	for _, r := range resp.Data.Results {
		q := r.Quote
		out[r.Symbol] = Quote{
			Symbol: r.Symbol, Bid: num(q.Bid), Ask: num(q.Ask), Last: num(q.Last),
			PrevClose: num(q.PrevClose), PrevCloseDate: q.PrevCloseDate, State: q.State,
			BidTime: ts(q.BidTime), AskTime: ts(q.AskTime), LastTime: ts(q.LastTime),
		}
	}
	return out, nil
}

func num(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return f
}

func ts(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

// FetchUpcomingEarnings returns, per symbol, report dates from today through
// the next 14 days (one calendar call; enough for the 3-session blackout).
func FetchUpcomingEarnings(ctx context.Context, c market.Caller, symbols []string, today string) (map[string][]string, error) {
	raw, err := c.Call(ctx, "get_earnings_calendar", map[string]any{
		"symbols": symbols, "start_date": today, "days": 14,
	})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data struct {
			Results []struct {
				Symbol string `json:"symbol"`
				Report struct {
					Date   string `json:"date"`
					Timing string `json:"timing"`
				} `json:"report"`
			} `json:"results"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("trade: earnings calendar: %w", err)
	}
	out := map[string][]string{}
	for _, r := range resp.Data.Results {
		if r.Report.Date != "" {
			out[r.Symbol] = append(out[r.Symbol], r.Report.Date)
		}
	}
	return out, nil
}

// FetchFractional returns which symbols the account can buy in fractional
// shares during regular hours. Needs the account number.
func FetchFractional(ctx context.Context, c market.Caller, account string, symbols []string) (map[string]bool, error) {
	out := map[string]bool{}
	for i := 0; i < len(symbols); i += 20 {
		part := symbols[i:min(i+20, len(symbols))]
		raw, err := c.Call(ctx, "get_equity_tradability", map[string]any{"account_number": account, "symbols": part})
		if err != nil {
			return nil, err
		}
		got, err := parseFractional(raw)
		if err != nil {
			return nil, err
		}
		maps.Copy(out, got)
	}
	return out, nil
}

// parseFractional reads tradability results. A symbol counts as fractional
// only if fractional_tradability is "tradable", it is tradeable and active,
// and no account-type entry says "untradable" (Robinhood's guide: any
// untradable flag overrides the rest). Fractional orders are regular-hours
// only, which is when the trader acts.
func parseFractional(raw []byte) (map[string]bool, error) {
	var resp struct {
		Data struct {
			Results []struct {
				Symbol     string `json:"symbol"`
				Fractional string `json:"fractional_tradability"`
				Tradeable  bool   `json:"tradeable"`
				State      string `json:"state"`
				ByAccount  []struct {
					Tradability string `json:"account_type_tradability"`
				} `json:"account_type_tradabilities"`
			} `json:"results"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("trade: tradability: %w", err)
	}
	out := map[string]bool{}
	for _, r := range resp.Data.Results {
		ok := r.Fractional == "tradable" && r.Tradeable && r.State == "active"
		for _, a := range r.ByAccount {
			if a.Tradability != "tradable" {
				ok = false
			}
		}
		out[r.Symbol] = ok
	}
	return out, nil
}
