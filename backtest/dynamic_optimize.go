// utils/dynamic_optimize.go
package backtest

import (
	"fmt"

	"trendtraderv2025/m/v2/strategy"
)

// DynamicOptimizeParams runs OptimizeParams on the given bars
// and returns the best-performing parameter set.
func DynamicOptimizeParams(bars []strategy.Bar, tradeSize float64) (strategy.Params, error) {
	if len(bars) < 60 {
		return strategy.Params{}, fmt.Errorf("insufficient bars (%d)", len(bars))
	}

	results := OptimizeParams(bars, tradeSize)
	if len(results) == 0 {
		return strategy.Params{}, fmt.Errorf("no optimization results")
	}

	best := results[0]
	return best.Params, nil
}
