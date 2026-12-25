package summary

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type MonthSummary struct {
	Symbol        string `json:"symbol"`
	Month         string `json:"month"`
	CompletedDays int    `json:"completed_days"`
	LastUpdated   string `json:"last_updated"`
	Days          []struct {
		Date   string  `json:"date"`
		PnL    float64 `json:"pnl"`
		Trades int     `json:"trades"`
	} `json:"days"`
	MonthPnL       float64 `json:"month_pnl"`
	MonthCashStart float64 `json:"month_cash_start"`
	MonthCashEnd   float64 `json:"month_cash_end"`
}

func LoadMonthSummary(symbol string, month time.Time) (*MonthSummary, error) {
	summaryDir := filepath.Join("data", symbol, "backtest_summary")
	os.MkdirAll(summaryDir, 0755)
	summaryFile := filepath.Join(summaryDir, fmt.Sprintf("%s.json", month.Format("2006-01")))

	var summary MonthSummary
	data, err := os.ReadFile(summaryFile)
	if err != nil {
		// start fresh
		summary = MonthSummary{
			Symbol: symbol,
			Month:  month.Format("2006-01"),
		}
		return &summary, nil
	}
	if json.Unmarshal(data, &summary) != nil {
		return nil, fmt.Errorf("failed to parse summary: %v", err)
	}
	return &summary, nil
}

func SaveMonthSummary(summary *MonthSummary) error {
	summary.LastUpdated = time.Now().Format(time.RFC3339)
	summaryDir := filepath.Join("data", summary.Symbol, "backtest_summary")
	summaryFile := filepath.Join(summaryDir, fmt.Sprintf("%s.json", summary.Month))
	data, _ := json.MarshalIndent(summary, "", "  ")
	return os.WriteFile(summaryFile, data, 0644)
}

func LoadAllSummaries(symbol string) []MonthSummary {
	dir := filepath.Join("data", symbol)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var summaries []MonthSummary
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "_summary.json") {
			path := filepath.Join(dir, e.Name())
			s, err := LoadMonthSummaryFile(path)
			if err == nil {
				summaries = append(summaries, s)
			}
		}
	}

	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].Month < summaries[j].Month
	})
	return summaries
}

// === LoadMonthSummaryFile ===
// Loads a single summary JSON file by path.
func LoadMonthSummaryFile(path string) (MonthSummary, error) {
	var s MonthSummary
	data, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, err
	}
	return s, nil
}
