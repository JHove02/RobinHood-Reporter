// Package trade is the paper (later real) trader from docs/trading-spec.md.
// Claude proposes; this package decides what is allowed. Every limit here is
// a ceiling: config/trading.local.json may lower a value, never raise it.
//
// This file is the trading safety boundary. Agents must not edit it (the
// user adds Edit(internal/trade/limits.go) to permissions.deny); a change to
// a limit or to the enabled strategies is the user's decision.
package trade

import "time"

const (
	// StartingCash is the paper account's starting balance.
	StartingCash = 100.0
	// TotalMax caps the cost basis of open positions plus today's buys.
	TotalMax = 100.0
	// OrderMax and OrderMin bound one buy, in dollars.
	OrderMax = 25.0
	OrderMin = 1.0
	// BuysPerDay counts buys across all runs of a session.
	BuysPerDay = 3
	// PositionsPerStrategy caps open positions per strategy.
	PositionsPerStrategy = 2
	// LossStop: new buys stop once equity falls this far below StartingCash.
	LossStop = 20.0
	// MaxSpread is the widest bid-ask spread (as a fraction of the midpoint)
	// at which a market order may be sent.
	MaxSpread = 0.005
	// MaxQuoteAge is the oldest bid/ask allowed for an order.
	MaxQuoteAge = 60 * time.Second
	// MarketBuffer keeps orders out of the session's first and last minutes.
	MarketBuffer = 15 * time.Minute
	// RunWindow is how late a scheduled run may start; later runs are missed.
	RunWindow = 20 * time.Minute
	// EarningsBlackout blocks new buys this many sessions before a report.
	EarningsBlackout = 3
	// SwitchOffTrades and a negative expectancy switch a strategy off.
	SwitchOffTrades = 20
)

// EnabledStrategies are the playbook strategies allowed to trade
// (docs/strategies.md): dip and breakout passed the backtest gate; momentum
// is enabled by the user's override of 2026-12-15.
var EnabledStrategies = []string{"dip", "breakout", "momentum"}

// RunTimes are the scheduled decision runs, Central time.
var RunTimes = []string{"09:15", "11:45", "14:15"}
