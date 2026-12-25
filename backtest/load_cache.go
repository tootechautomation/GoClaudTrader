package backtest

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
	"trendtraderv2025/m/v2/config"
)

// LoadCachedBars reads a JSON bar file (same as used by backtest & mock)
func LoadCachedBars(filePath string) ([]config.CachedBar, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("read cache: %w", err)
	}

	var bars []config.CachedBar
	if err := json.Unmarshal(data, &bars); err != nil {
		return nil, fmt.Errorf("decode cache: %w", err)
	}
	return bars, nil
}

// ParseDate converts "20251014 09:30:00 US/Eastern" into time.Time
func ParseDate(dateStr string) time.Time {
	eastern, _ := time.LoadLocation("America/New_York")
	layout := "20060102 15:04:05"
	// strip trailing "US/Eastern" if present
	clean := strings.TrimSpace(strings.TrimSuffix(dateStr, "US/Eastern"))
	t, _ := time.ParseInLocation(layout, clean, eastern)
	return t
}
