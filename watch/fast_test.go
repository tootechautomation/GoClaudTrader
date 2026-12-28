package watch

import (
	"math"
	"testing"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

func TestFastTradeTakesHalfThenStopsAtEntry(t *testing.T) {
	at := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	b := &book{costs: FastCosts{MakerPct: 0, TakerPct: 0}, trades: []FastTrade{
		{Symbol: "SOXL/USD", Rule: FastReversal, Side: 1, Entry: 100, Stop: 98, Risk: 2, Opened: at, Seen: at, Best: 100}}}
	bar := func(min int, high, low float64) []strategy.Bar {
		return []strategy.Bar{{Time: at.Add(time.Duration(min) * time.Minute), Open: 100, High: high, Low: low, Close: high}}
	}
	if notes, _ := b.price("SOXL/USD", bar(1, 102.5, 99), time.Minute); len(notes) != 0 || !b.trades[0].Half || b.trades[0].Stop != 100 {
		t.Fatalf("want half off and the stop at entry: %+v", b.trades[0])
	}
	// The same minute seen again must not stop it out on its earlier low.
	if notes, _ := b.price("SOXL/USD", bar(1, 102.5, 99), time.Minute); len(notes) != 0 {
		t.Fatalf("closed on a price from before the stop was raised: %v", notes)
	}
	notes, _ := b.price("SOXL/USD", bar(2, 101, 99.9), time.Minute)
	got := b.trades[0]
	// Half made 1R and half came out level: 1% on $1000.
	if len(notes) != 1 || got.Closed.IsZero() || math.Abs(got.Result-10) > 1e-9 || math.Abs(got.R-0.5) > 1e-9 {
		t.Fatalf("want +$10, +0.5R: %v %+v", notes, got)
	}
}

func TestFastDipOrderFillsAndIsNotStoppedByTheSameHigh(t *testing.T) {
	at := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	b := &book{trades: []FastTrade{{Symbol: "BTC/USD", Rule: FastDip, Side: -1, Entry: 100, Stop: 102, Risk: 2, Waiting: true, Opened: at, Seen: at, Best: 100}}}
	up := []strategy.Bar{{Time: at, Open: 99, High: 100.5, Low: 97, Close: 100}}
	if notes, _ := b.price("BTC/USD", up, time.Minute); len(notes) != 1 || b.trades[0].Waiting {
		t.Fatalf("want a fill: %+v", b.trades[0])
	}
	if b.price("BTC/USD", up, time.Minute); b.trades[0].Half {
		t.Fatal("the low before the fill counted toward the target")
	}
}
