package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/notify"
	"trendtraderv2025/m/v2/planner"
)

// newPlanner reads daily closes from the monitor's source.
func newPlanner(cfg *config.Config, feeds market.Set) *planner.Tracker {
	mc := cfg.Monitor.WithDefaults()
	return planner.New(cfg.Plan, mc.Symbols, mc.JournalDir, func(ctx context.Context, symbol string) ([]float64, time.Time, error) {
		// A new feed each time: a used one only returns candles it hasn't given before.
		feed, err := feeds.Build("1d", time.Minute)
		if err != nil {
			return nil, time.Time{}, err
		}
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second) // includes waiting behind the charts
		defer cancel()
		snap, err := feed.Fetch(ctx, symbol)
		if err != nil {
			return nil, time.Time{}, err
		}
		if len(snap.Closed) == 0 {
			return nil, time.Time{}, fmt.Errorf("no finished daily candles")
		}
		closes := make([]float64, len(snap.Closed))
		for i, b := range snap.Closed {
			closes[i] = b.Close
		}
		return closes, snap.Closed[len(snap.Closed)-1].Time, nil
	})
}

// runPlanAlert makes today's check once and exits, for use from a scheduler.
func runPlanAlert() error {
	cfg := mustLoadConfig()
	mc := cfg.Monitor.WithDefaults()
	if mc.Source == "test" {
		return fmt.Errorf("the plan needs real prices; set monitor.source")
	}
	alerts, err := notify.FromEnv(os.Getenv)
	if err != nil {
		return err
	}
	if alerts == nil {
		return fmt.Errorf("no alerts are set up; put TELEGRAM_BOT_TOKEN and TELEGRAM_CHAT_ID in .env next to config.json")
	}
	feeds, err := market.New(mc)
	if err != nil {
		return err
	}
	t := newPlanner(cfg, feeds)
	t.Notify = alerts.Send
	text, err := t.Check(context.Background())
	alerts.Close(time.Minute)
	if err != nil {
		return err
	}
	if text == "" {
		fmt.Println("Today's close was already handled.")
		return nil
	}
	fmt.Println(text)
	if w := alerts.Warnings(); len(w) > 0 {
		return fmt.Errorf("%s", w[0])
	}
	return nil
}
