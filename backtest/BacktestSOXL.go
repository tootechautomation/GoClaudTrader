package backtest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/strategy"
	"trendtraderv2025/m/v2/summary"
	"trendtraderv2025/m/v2/utils"
)

type CachedBar struct {
	Time                   string  `json:"Time"`
	Open, High, Low, Close float64 `json:"Open,omitempty","High,omitempty","Low,omitempty","Close,omitempty"`
	Volume                 float64 `json:"Volume,omitempty"`
}

var allResults [][]OptResult // global optimization collection

// dailyEquityTrailBacktest checks if equity fell below daily threshold during backtest
func dailyEquityTrailBacktest(current, start, back float64) (bool, string) {
	if back <= 0 {
		return false, ""
	}
	if current < start-back {
		msg := fmt.Sprintf("💰 daily equity trail hit (%.2f < %.2f - %.2f)",
			current, start, back)
		return true, msg
	}
	return false, ""
}

// === BacktestSOXL ===
func BacktestSOXL(period string) error {
	cfg := config.GetConfig()

	// 🧠 Load previous optimized params if available
	prevBest, err := LoadBestConfig()
	if err == nil {
		fmt.Printf("📈 Using previously optimized params: EMA(%d,%d) ClampATR=%.2f Band=%.2f Conf=%.2f\n",
			prevBest.EMAFast, prevBest.EMASlow, prevBest.ClampATR,
			prevBest.BandTouchATR, prevBest.MidlineConfidence)
	}

	symbol := cfg.TradeSymbol
	cacheDir := filepath.Join("data", symbol)
	_ = os.MkdirAll(cacheDir, 0755)
	eastern, _ := time.LoadLocation("America/New_York")
	year := cfg.ReplayYear
	if year == 0 {
		year = time.Now().Year()
	}

	// 💰 Cash tracking
	startCashGlobal := cfg.Paper.StartingCash
	cash := startCashGlobal
	totalPnL := 0.0
	var trail bool
	var reason string

	fmt.Printf("=== 📊 Backtesting %s (%s-min candles) ===\n", symbol, period)
	//totalPnL = 0

	for _, m := range cfg.BacktestMonths {
		startDate := time.Date(year, time.Month(m), 1, 16, 0, 0, 0, eastern)
		endDate := startDate.AddDate(0, 1, -1)
		monthPnL := 0.0
		monthName := startDate.Format("January 2006")

		// Carry forward cash from previous month
		startCash := cash

		fmt.Printf("\n===== Starting Backtest for %s =====\n", monthName)
		monthSummary, _ := summary.LoadMonthSummary(symbol, startDate)
		completedDays := make(map[string]bool)
		for _, d := range monthSummary.Days {
			completedDays[d.Date] = true
		}

		for curr := endDate; !curr.Before(startDate); curr = curr.AddDate(0, 0, -1) {
			if curr.Weekday() == time.Saturday || curr.Weekday() == time.Sunday {
				continue
			}
			dayKey := curr.Format("2006-01-02")

			// 🧩 Skip day if already backtested
			if completedDays[dayKey] {
				fmt.Printf("⏩ Skipping %s (already backtested)\n", dayKey)
				continue
			}

			if cfg.Safety.Enabled {
				maxEq := startCash

				if cash > maxEq {
					maxEq = cash
				}

				if cfg.Safety.EnableEquityTrail {
					//trail, reason := lt.EquityTrail(cash, maxEq, cfg.Safety.EquityTrail)
					trail, reason = dailyEquityTrailBacktest(cash, startCash, cfg.Safety.EquityTrail)
				}
				if trail {
					fmt.Printf("💰 %s\n", reason)
					break // stop trading for day
				}

				if cfg.Safety.EnableDailyLoss {
					hit, reason := utils.CheckSessionDrawdown(cash, startCash, cfg.Safety.MaxDailyLoss)
					if hit {
						fmt.Printf("🛑 %s\n", reason)
						break
					}
				}
			}

			bars, err := utils.FetchOrCacheDayBars(symbol, curr)
			if err != nil {
				if strings.Contains(err.Error(), "skipped") {
					fmt.Printf("⏩ Skipped %s (marked failed)\n", curr.Format("2006-01-02"))
					continue
				}
				fmt.Printf("❌ Fetch failed %s: %v\n", curr.Format("2006-01-02"), err)
				continue
			}

			layout := "20060102 15:04:05"
			filtered := make([]config.CachedBar, 0, len(bars))

			for _, b := range bars {
				dateStr := strings.TrimSpace(strings.TrimSuffix(b.Date, "US/Eastern"))
				t, err := time.ParseInLocation(layout, dateStr, eastern)
				if err != nil {
					fmt.Printf("⛔ Parse fail %s: %v\n", b.Date, err)
					continue
				}

				h, m := t.Hour(), t.Minute()
				if (h > 9 || (h == 9 && m >= 30)) && (h < 16 || (h == 16 && m == 0)) {
					b.Date = t.Format("2006-01-02 15:04:05")
					filtered = append(filtered, b)
				}
			}
			fmt.Printf("🧩 %s — Filtered %d bars from %d total\n", dayKey, len(filtered), len(bars))
			if len(filtered) < 50 {
				fmt.Printf("⚠️ %s — insufficient bars (%d)\n", dayKey, len(filtered))
				continue
			}

			// Convert to strategy bars
			sb := make([]strategy.Bar, len(filtered))
			for i := range filtered {
				parsed, _ := time.ParseInLocation("2006-01-02 15:04:05", filtered[i].Date, eastern)
				sb[i] = strategy.Bar{
					Time:   parsed,
					Open:   filtered[i].Open,
					High:   filtered[i].High,
					Low:    filtered[i].Low,
					Close:  filtered[i].Close,
					Volume: filtered[i].Volume,
				}
			}

			// 🔍 Optimize & trade
			optResults := OptimizeParams(sb, cfg.TradeShares)
			allResults = append(allResults, optResults)
			best := optResults[0]

			dayPnL, trades := strategy.ReverseAtTrend(sb, best.Params)

			fmt.Printf("🧾 Trades for %s:\n", dayKey)
			for _, t := range trades {
				fmt.Printf("  %s %s @ %.2f → %s @ %.2f | PnL $%.2f | %s\n",
					t.Side,
					t.EntryTime.In(eastern).Format("15:04"),
					t.Entry,
					t.ExitTime.In(eastern).Format("15:04"),
					t.Exit,
					t.PnL,
					t.Reason)
			}

			cash += dayPnL
			totalPnL += dayPnL
			monthPnL += dayPnL

			monthSummary.Days = append(monthSummary.Days, struct {
				Date   string  `json:"date"`
				PnL    float64 `json:"pnl"`
				Trades int     `json:"trades"`
			}{
				Date:   dayKey,
				PnL:    dayPnL,
				Trades: len(trades),
			})
			monthSummary.CompletedDays++
			_ = summary.SaveMonthSummary(monthSummary)
			fmt.Printf("✅ %s | PnL: $%.2f | Cash: $%.2f\n", dayKey, dayPnL, cash)
		}

		// 🧮 Monthly totals
		monthPnL = 0
		for _, d := range monthSummary.Days {
			monthPnL += d.PnL
		}
		monthSummary.MonthCashStart = startCash
		monthSummary.MonthPnL = monthPnL
		monthSummary.MonthCashEnd = startCash + monthPnL
		cash = monthSummary.MonthCashEnd // carry forward
		summary.SaveMonthSummary(monthSummary)

		fmt.Println("\n📅 Daily Breakdown:")
		fmt.Printf("%-12s | %-8s | %-8s\n", "Date", "Trades", "PnL")
		fmt.Println(strings.Repeat("-", 32))
		for _, d := range monthSummary.Days {
			fmt.Printf("%-12s | %-8d | $%-8.2f\n", d.Date, d.Trades, d.PnL)
		}
		fmt.Printf("\n🏁 %s Summary: PnL $%.2f | End Cash $%.2f\n",
			monthName, monthSummary.MonthPnL, monthSummary.MonthCashEnd)
	}

	// === 🔢 Global combined summary ===
	AggregateOptimization(allResults)

	summaries := summary.LoadAllSummaries(symbol)
	finalCash := cash
	startCash := startCashGlobal
	if len(summaries) > 0 {
		startCash = summaries[0].MonthCashStart
		finalCash = summaries[len(summaries)-1].MonthCashEnd
		for _, s := range summaries {
			totalPnL += s.MonthPnL
		}
	}

	fmt.Printf("\n=== 🏁 Combined Backtest Summary ===\n")
	fmt.Printf("Start Cash:  $%.2f\n", startCash)
	fmt.Printf("Total PnL:   $%.2f\n", finalCash-startCash)
	fmt.Printf("Final Value: $%.2f\n", finalCash)
	fmt.Printf("Return:      %.2f%%\n", (finalCash-startCash)/startCash*100)
	return nil
}
