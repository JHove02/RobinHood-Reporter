package dashboard

import (
	"fmt"
	"html/template"
	"sync/atomic"
)

// explainer is the plain-English text behind a "?" button. Concept, when
// set, links to the Concepts page if that concept has been taught.
type explainer struct {
	Title, Text, Concept string
}

var explainers = map[string]explainer{
	"index":     {"Index", "A basket of stocks used to measure part of the market. The S&P 500 tracks about 500 large US companies; the Nasdaq-100 the 100 biggest non-financial Nasdaq companies (tech-heavy); the Dow 30 long-established companies.", "Market-cap weighting"},
	"vix":       {"VIX (\"fear gauge\")", "How much movement traders expect from the S&P 500 over the next 30 days, based on option prices. Low teens usually means calm; 20s and up means nervous.", ""},
	"etf":       {"ETF", "Exchange-traded fund: a fund you buy and sell like one stock, holding a whole basket. SPY holds the S&P 500; XLK holds tech stocks.", ""},
	"sector":    {"Sectors", "The market is split into 11 groups of companies in similar businesses. Comparing them shows where money is flowing: into steady 'defensive' groups (health care, staples, utilities) or fast-growing ones (tech).", ""},
	"change":    {"Daily change", "How much the price moved from the previous trading day's closing price, in percent. ▲ and blue mean up; ▼ and red mean down.", ""},
	"range52":   {"52-week range", "The lowest and highest prices over the past year. The marker shows where today's price sits: far left means near the yearly low, far right near the high.", ""},
	"rsi":       {"RSI (Relative Strength Index)", "A 0–100 gauge of how hard a stock has been bought or sold over the last 14 days. Below 30 is called 'oversold' (heavy selling), above 70 'overbought' (heavy buying). It describes recent momentum, not the future.", ""},
	"macd":      {"MACD", "Compares a fast and a slow moving average of the price. When the MACD line is above its signal line (positive histogram), short-term momentum is improving; below means it is weakening.", ""},
	"pe":        {"P/E ratio", "Price divided by the last year's earnings per share: how many dollars investors pay for each $1 of yearly profit. Higher often means investors expect faster growth.", ""},
	"pb":        {"P/B ratio", "Price divided by book value (what the company's assets minus debts are worth on paper).", ""},
	"marketcap": {"Market cap", "The company's total stock market value: share price × number of shares. Bigger companies move cap-weighted indexes more.", "Market-cap weighting"},
	"dividend":  {"Dividend yield", "Yearly cash dividends per share as a percent of the share price.", ""},
	"volume":    {"Volume", "How many shares traded. Big moves on high volume carry more conviction than on low volume.", ""},
	"target":    {"Analyst price target", "Professional analysts' average estimate of where the stock might trade in about a year. Targets update slowly, so after a sharp drop the 'upside' can look very large.", ""},
	"analysts":  {"Buy / Hold / Sell", "How many analysts covering the stock rate it buy, hold, or sell. One input among many, not a prediction.", ""},
	"eps":       {"EPS (earnings per share)", "Company profit divided by the number of shares. Analysts publish an estimate before each report; beating it often lifts the stock, missing it often hurts.", ""},
	"earnings":  {"Earnings report", "A company's quarterly scorecard: sales, profit, and usually a forecast. Released before the market opens (am) or after it closes (pm).", ""},
	"movers":    {"Movers", "Stocks with the biggest moves today, from Robinhood's 'Daily movers' list. Penny stocks under $1 are left out.", ""},
}

var helpSeq atomic.Int64

// help renders a "?" button with a native popover holding the explainer.
// concepts lists taught concepts (lowercased) so the popover can link there.
func help(key string, concepts map[string]bool) template.HTML {
	e, ok := explainers[key]
	if !ok {
		return ""
	}
	id := fmt.Sprintf("help-%s-%d", key, helpSeq.Add(1))
	link := ""
	if e.Concept != "" && concepts[toLower(e.Concept)] {
		link = fmt.Sprintf(` <a href="/concepts#%s">Learn more in Concepts →</a>`, template.HTMLEscapeString(slug(e.Concept)))
	}
	return template.HTML(fmt.Sprintf(
		`<button type="button" class="help" popovertarget="%s" aria-label="What is %s?">?</button>`+
			`<div popover id="%s" class="help-pop"><strong>%s</strong><p>%s%s</p></div>`,
		id, template.HTMLEscapeString(e.Title), id,
		template.HTMLEscapeString(e.Title), template.HTMLEscapeString(e.Text), link))
}

func toLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

func slug(s string) string {
	out := []byte{}
	for _, c := range []byte(toLower(s)) {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			out = append(out, c)
		case len(out) > 0 && out[len(out)-1] != '-':
			out = append(out, '-')
		}
	}
	return string(out)
}
