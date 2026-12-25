package backtest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"trendtraderv2025/m/v2/strategy"
)

type GlobalResult struct {
	Key        string
	TotalPnL   float64
	TradeCount int
	DaysUsed   int
	Params     strategy.Params
}

type BestConfig struct {
	EMAFast            int     `json:"ema_fast"`
	EMASlow            int     `json:"ema_slow"`
	ClampATR           float64 `json:"clamp_atr"`
	BandTouchATR       float64 `json:"band_touch_atr"`
	MidlineConfidence  float64 `json:"midline_confidence"`
	AverageDailyTrades int     `json:"avg_daily_trades"`
	AverageDailyProfit float64 `json:"avg_daily_profit"`
	TotalDays          int     `json:"total_days"`
	TotalPnL           float64 `json:"total_pnl"`
}

// AggregateOptimization analyzes all daily optimizer outputs, finds the best parameter set,
// saves it to disk, and can be reloaded on next run.
func AggregateOptimization(optResults [][]OptResult) BestConfig {
	aggregate := map[string]*GlobalResult{}

	for _, dayResults := range optResults {
		for _, r := range dayResults {
			key := fmt.Sprintf("EMA(%d,%d)_ATR%.2f_Band%.2f_Conf%.2f",
				r.Params.EMAFast, r.Params.EMASlow, r.Params.ClampATR,
				r.Params.BandTouchATR, r.Params.MidlineFlipConfidence)

			if _, exists := aggregate[key]; !exists {
				aggregate[key] = &GlobalResult{Key: key, Params: r.Params}
			}
			agg := aggregate[key]
			agg.TotalPnL += r.PnL
			agg.TradeCount += r.Trades
			agg.DaysUsed++
		}
	}

	// Rank by total PnL
	var best *GlobalResult
	for _, v := range aggregate {
		if best == nil || v.TotalPnL > best.TotalPnL {
			best = v
		}
	}

	if best == nil {
		fmt.Println("⚠️ No optimization data found.")
		return BestConfig{}
	}

	bestConfig := BestConfig{
		EMAFast:           best.Params.EMAFast,
		EMASlow:           best.Params.EMASlow,
		ClampATR:          best.Params.ClampATR,
		BandTouchATR:      best.Params.BandTouchATR,
		MidlineConfidence: best.Params.MidlineFlipConfidence,
		AverageDailyTrades: func() int {
			if best.DaysUsed == 0 {
				return 0
			}
			return best.TradeCount / best.DaysUsed
		}(),
		AverageDailyProfit: func() float64 {
			if best.DaysUsed == 0 {
				return 0
			}
			return best.TotalPnL / float64(best.DaysUsed)
		}(),
		TotalDays: best.DaysUsed,
		TotalPnL:  best.TotalPnL,
	}

	outPath := filepath.Join("data", "BestParams.json")
	data, _ := json.MarshalIndent(bestConfig, "", "  ")
	_ = os.WriteFile(outPath, data, 0644)

	fmt.Printf("\n=== 🧠 Global Optimization Summary ===\n")
	fmt.Printf("🏆 Best: EMA(%d,%d) | ClampATR=%.2f | Band=%.2f | Conf=%.2f\n",
		best.Params.EMAFast, best.Params.EMASlow, best.Params.ClampATR,
		best.Params.BandTouchATR, best.Params.MidlineFlipConfidence)
	fmt.Printf("💰 TotalPnL: $%.2f | AvgDaily: $%.2f | AvgTrades: %d | Days: %d\n",
		bestConfig.TotalPnL, bestConfig.AverageDailyProfit,
		bestConfig.AverageDailyTrades, bestConfig.TotalDays)
	fmt.Printf("💾 Saved → %s\n", outPath)

	return bestConfig
}

// LoadBestConfig reads the last optimized parameters from disk if available.
func LoadBestConfig() (*BestConfig, error) {
	path := filepath.Join("data", "BestParams.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("no previous optimization found: %v", err)
	}
	var cfg BestConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}
