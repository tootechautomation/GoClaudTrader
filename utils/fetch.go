package utils

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"trendtraderv2025/m/v2/config"
)

// FetchOrCacheDayBars loads a day of bars from the local cache in data/<symbol>.
// Backtests run on cached data only: a day that is missing, or has fewer than
// 80% of the expected bars, returns an error and is skipped by the caller.
func FetchOrCacheDayBars(symbol string, date time.Time) ([]config.CachedBar, error) {
	dayKey := date.Format("2006-01-02")
	cacheFile := filepath.Join("data", symbol, fmt.Sprintf("%s_%s.json", symbol, dayKey))

	period, err := strconv.ParseInt(config.GetConfig().Period, 10, 64)
	if err != nil || period <= 0 {
		period = 1
	}
	expectedBars := float64(60/period) * 6.5
	minBars := int(expectedBars * 8 / 10)

	data, err := os.ReadFile(cacheFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("no cached data for %s (%s)", dayKey, cacheFile)
		}
		return nil, err
	}
	var bars []config.CachedBar
	if err := json.Unmarshal(data, &bars); err != nil {
		return nil, fmt.Errorf("corrupt cache file %s: %w", cacheFile, err)
	}
	if len(bars) < minBars {
		return nil, fmt.Errorf("cached data for %s is incomplete (%d of %d bars)", dayKey, len(bars), int(expectedBars))
	}
	fmt.Printf("📦 Using cached data for %s (%d bars)\n", dayKey, len(bars))
	return bars, nil
}
