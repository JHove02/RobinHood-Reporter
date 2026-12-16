package report

// Response shapes of the Robinhood MCP tools used here (only the fields we
// read). Recorded from live responses on 2026-12-06; see testdata/.

type quotesResp struct {
	Data struct {
		Results []struct {
			Symbol string `json:"symbol"`
			Quote  struct {
				LastTradePrice        Num    `json:"last_trade_price"`
				VenueLastTradeTime    string `json:"venue_last_trade_time"`
				AdjustedPreviousClose Num    `json:"adjusted_previous_close"`
				PreviousClose         Num    `json:"previous_close"`
				PreviousCloseDate     string `json:"previous_close_date"`
				State                 string `json:"state"`
				HasTraded             bool   `json:"has_traded"`
			} `json:"quote"`
		} `json:"results"`
	} `json:"data"`
}

type indexesResp struct {
	Data struct {
		Indexes []struct {
			ID     string `json:"id"`
			Symbol string `json:"symbol"`
		} `json:"indexes"`
		Restricted []struct {
			Symbol  string `json:"symbol"`
			Message string `json:"message"`
		} `json:"restricted"`
	} `json:"data"`
}

type indexQuotesResp struct {
	Data struct {
		Quotes []struct {
			Symbol string `json:"symbol"`
			Value  Num    `json:"value"`
		} `json:"quotes"`
	} `json:"data"`
}

// bar covers both equity bars (close_price) and index bars (close_value).
type bar struct {
	BeginsAt     string `json:"begins_at"`
	ClosePrice   Num    `json:"close_price"`
	CloseValue   Num    `json:"close_value"`
	Interpolated bool   `json:"interpolated"`
}

func (b bar) close() Num {
	if b.ClosePrice.OK {
		return b.ClosePrice
	}
	return b.CloseValue
}

// date is the bar's UTC calendar date; daily bars are labeled 00:00Z.
func (b bar) date() string {
	if len(b.BeginsAt) >= 10 {
		return b.BeginsAt[:10]
	}
	return ""
}

type historicalsResp struct {
	Data struct {
		Results []struct {
			Symbol string `json:"symbol"`
			Bars   []bar  `json:"bars"`
		} `json:"results"`
	} `json:"data"`
}

type fundamentalsResp struct {
	Data struct {
		Results []struct {
			Symbol    string `json:"symbol"`
			High52    Num    `json:"high_52_weeks"`
			Low52     Num    `json:"low_52_weeks"`
			PE        Num    `json:"pe_ratio"`
			MarketCap Num    `json:"market_cap"`
			Sector    string `json:"sector"`
			Industry  string `json:"industry"`
		} `json:"results"`
	} `json:"data"`
}

type ratingsResp struct {
	Data struct {
		Results []struct {
			Symbol  string `json:"symbol"`
			Ratings *struct {
				MeanTarget Num `json:"mean_price_target"`
				Buy        int `json:"num_buy_ratings"`
				Hold       int `json:"num_hold_ratings"`
				Sell       int `json:"num_sell_ratings"`
			} `json:"ratings"`
		} `json:"results"`
	} `json:"data"`
}

type indicatorsResp struct {
	Data struct {
		Results []struct {
			Symbol     string `json:"symbol"`
			Indicators []struct {
				Series []seriesPoint `json:"series"`
			} `json:"indicators"`
		} `json:"results"`
	} `json:"data"`
}

// seriesPoint is one bar of a technical-indicator series.
type seriesPoint struct {
	BeginsAt string `json:"begins_at"` // UTC; daily bars begin at 00:00Z on the session date
	Value    Num    `json:"value"`
}

type popularListsResp struct {
	Data struct {
		Lists []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"lists"`
	} `json:"data"`
}

type watchlistItemsResp struct {
	Data struct {
		Items []struct {
			Symbol     string `json:"symbol"`
			ObjectType string `json:"object_type"`
		} `json:"items"`
	} `json:"data"`
}

type earningsResp struct {
	Data struct {
		Results []struct {
			Symbol string `json:"symbol"`
			EPS    struct {
				Estimate Num `json:"estimate"`
				Actual   Num `json:"actual"`
			} `json:"eps"`
			Report struct {
				Date     string `json:"date"`
				Timing   string `json:"timing"`
				Verified bool   `json:"verified"`
			} `json:"report"`
		} `json:"results"`
	} `json:"data"`
}
