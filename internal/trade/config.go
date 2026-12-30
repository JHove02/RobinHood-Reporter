package trade

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
)

// Config is config/trading.local.json (gitignored; the user edits it, agents
// do not). Every limit is optional and may only lower the ceiling in
// limits.go: a higher value is ignored.
type Config struct {
	// Enabled false is the kill switch, like the trading/STOP file.
	Enabled *bool `json:"enabled,omitempty"`
	// Phase 1 is paper trading, the only phase built so far.
	Phase int `json:"phase,omitempty"`
	// AccountNumber is the MCP account, used for the tradability check.
	AccountNumber string `json:"account_number,omitempty"`

	TotalMax   float64 `json:"total_max,omitempty"`
	OrderMax   float64 `json:"order_max,omitempty"`
	BuysPerDay int     `json:"buys_per_day,omitempty"`
	// Strategies optionally narrows EnabledStrategies.
	Strategies []string `json:"strategies,omitempty"`
	// Reenabled lets the user turn a switched-off strategy back on: only
	// trades closed after this date count toward the automatic switch-off.
	Reenabled map[string]string `json:"reenabled,omitempty"`
}

// Limits are the effective limits: the ceilings, lowered by the config.
type Limits struct {
	TotalMax   float64
	OrderMax   float64
	OrderMin   float64
	BuysPerDay int
	Strategies []string
}

// LoadConfig reads path. A missing file means phase 1 with the ceilings.
func LoadConfig(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Config{Phase: 1}, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("trade: %s: %w", path, err)
	}
	if c.Phase == 0 {
		c.Phase = 1
	}
	return c, nil
}

// On reports whether the config allows trading at all.
func (c Config) On() bool { return c.Enabled == nil || *c.Enabled }

// Limits returns the effective limits.
func (c Config) Limits() Limits {
	l := Limits{TotalMax: TotalMax, OrderMax: OrderMax, OrderMin: OrderMin, BuysPerDay: BuysPerDay}
	if c.TotalMax > 0 && c.TotalMax < l.TotalMax {
		l.TotalMax = c.TotalMax
	}
	if c.OrderMax > 0 && c.OrderMax < l.OrderMax {
		l.OrderMax = c.OrderMax
	}
	if c.BuysPerDay > 0 && c.BuysPerDay < l.BuysPerDay {
		l.BuysPerDay = c.BuysPerDay
	}
	for _, s := range EnabledStrategies {
		if len(c.Strategies) == 0 || contains(c.Strategies, s) {
			l.Strategies = append(l.Strategies, s)
		}
	}
	return l
}

func contains(xs []string, x string) bool { return slices.Contains(xs, x) }
