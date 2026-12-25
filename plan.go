package main

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/strategy"
	"trendtraderv2025/m/v2/ui"
)

// runPlan prints the long-term holdings plan from daily candles.
func runPlan(args []string) error {
	cfg := mustLoadConfig()
	mc := cfg.Monitor.WithDefaults()
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	source := fs.String("source", mc.Source, "weex, okx, kalshi or kraken")
	if err := fs.Parse(args); err != nil {
		return err
	}
	mc.Source = strings.ToLower(*source)
	feeds, err := market.New(mc)
	if err != nil {
		return err
	}
	feed, err := feeds.Build("1d", time.Minute)
	if err != nil {
		return err
	}
	fmt.Printf("Long-term holdings plan, from %s daily candles\n\n", feed.Name())
	fmt.Printf("%-10s %13s %10s %11s %8s\n", "SYMBOL", "PRICE", "MOMENTUM", "VOLATILITY", "HOLD")
	total := 0.0
	for _, sym := range mc.Symbols {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		snap, err := feed.Fetch(ctx, sym)
		cancel()
		if err != nil {
			fmt.Printf("%-10s %v\n", sym, err)
			continue
		}
		closes := make([]float64, len(snap.Closed))
		for i, b := range snap.Closed {
			closes[i] = b.Close
		}
		h, ok := strategy.HoldWeight(closes, len(mc.Symbols))
		if !ok {
			fmt.Printf("%-10s needs %d days of history, has %d\n", sym, strategy.HoldDays, len(closes))
			continue
		}
		total += h.Weight
		fmt.Printf("%-10s %13s %+9.0f%% %10.0f%% %7.1f%%\n", sym, ui.Price(snap.Last), h.Momentum*100, h.Volatility*100, h.Weight*100)
	}
	fmt.Printf("\nHold %.0f%% of the long-term account in coins and %.0f%% in cash. Check once a day, and trade only\n", total*100, max(0, 1-total)*100)
	fmt.Println("when a holding is more than 2 points off. This is separate from fixed weekly buying, which ignores momentum.")
	fmt.Println("Rule-based output from past prices, not a forecast.")
	return nil
}
