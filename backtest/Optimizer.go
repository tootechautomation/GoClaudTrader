package backtest

import (
	"fmt"
	"trendtraderv2025/m/v2/strategy"
)

type OptResult struct {
	Params strategy.Params
	PnL    float64
	Trades int
}

// OptimizeParams sweeps through parameter ranges and ranks by total PnL.
func OptimizeParams(bars []strategy.Bar, tradeShares float64) []OptResult {
	results := []OptResult{}

	for _, emaFast := range []int{8, 10, 12} {
		for _, emaSlow := range []int{21, 26, 34} {
			for _, clamp := range []float64{2.0, 2.3, 2.5, 2.8} {
				for _, band := range []float64{0.35, 0.45, 0.55} {
					for _, conf := range []float64{0.55, 0.60, 0.65} {
						params := strategy.Params{
							Horizon: 5, RegLookback: 30, ATRPeriod: 14,
							EMAFast: emaFast, EMASlow: emaSlow,
							ClampATR: clamp, PivotLeft: 3, PivotRight: 2,
							BandTouchATR: band, SlippagePerShare: 0.01,
							FeesPerTrade: 0.00, Units: tradeShares,
							MidlineFlipConfidence: conf,
						}

						pnl, trades := strategy.ReverseAtTrend(bars, params)

						results = append(results, OptResult{Params: params, PnL: pnl, Trades: len(trades)})
					}
				}
			}
		}
	}

	// Sort by PnL descending
	for i := 0; i < len(results); i++ {
		for j := i + 1; j < len(results); j++ {
			if results[j].PnL > results[i].PnL {
				results[i], results[j] = results[j], results[i]
			}
		}
	}

	fmt.Println("=== 🔍 Optimization Summary ===")
	for i, r := range results[:min(3, len(results))] {
		fmt.Printf("%d️⃣ PnL: $%.2f | Trades: %d | EMA(%d,%d) ClampATR=%.2f BandATR=%.2f Conf=%.2f\n",
			i+1, r.PnL, r.Trades, r.Params.EMAFast, r.Params.EMASlow,
			r.Params.ClampATR, r.Params.BandTouchATR, r.Params.MidlineFlipConfidence)
	}

	return results
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
