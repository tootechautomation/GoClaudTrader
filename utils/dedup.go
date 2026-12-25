package utils

import (
	"sort"
	"time"
	"trendtraderv2025/m/v2/strategy"
)

// DeduplicateBars removes duplicate timestamps and ensures ascending order.
func DeduplicateBars(bars []strategy.Bar) []strategy.Bar {
	if len(bars) == 0 {
		return bars
	}

	seen := make(map[time.Time]bool)
	clean := make([]strategy.Bar, 0, len(bars))
	for _, b := range bars {
		if !seen[b.Time] {
			seen[b.Time] = true
			clean = append(clean, b)
		}
	}

	// Ensure bars are sorted by time ascending
	sort.Slice(clean, func(i, j int) bool {
		return clean[i].Time.Before(clean[j].Time)
	})

	return clean
}
