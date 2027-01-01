package shadow

import (
	"context"
	"math"
	"testing"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/strategy"
)

var t0 = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

func bar(k int, o, h, l, c float64) strategy.Bar {
	return strategy.Bar{Time: t0.Add(time.Duration(k) * span), Open: o, High: h, Low: l, Close: c}
}

func long() monitor.Idea {
	return monitor.Idea{ID: 1, Symbol: "ETH/USD", Side: "long", Status: monitor.StatusOpen, Entry: 100,
		Stop: 90, InitialStop: 90, Size: 2, Notional: 200, FilledAt: t0.Add(time.Hour)}
}

func near(t *testing.T, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestHalfAtSixR(t *testing.T) {
	bars := []strategy.Bar{bar(0, 100, 200, 99, 101), bar(1, 101, 161, 100, 150), bar(2, 150, 170, 120, 130)}
	got := replay(Rules[2], long(), bars, levels{}, 130, 0)
	// The candle the order filled in doesn't count; one half of 2 units sold at 160, now 130.
	if len(got.Fills) != 1 || got.Fills[0].Price != 160 {
		t.Fatalf("fills %+v", got.Fills)
	}
	near(t, got.Diff, 30)
}

// channel makes candles with a fixed channel of 130 to 110 known for each of them.
func channel(bars ...strategy.Bar) ([]strategy.Bar, levels) {
	l := levels{}
	var all []strategy.Bar
	for k := 0; k <= minBars; k++ {
		all = append(all, bar(k-minBars-1, 100, 101, 99, 100))
	}
	for _, b := range append([]strategy.Bar{bar(0, 100, 101, 99, 100)}, bars...) {
		all = append(all, b)
		l[b.Time.Unix()] = level{upper: 130, lower: 110, ok: true}
	}
	return all, l
}

func TestChannelSellsAndBuysBack(t *testing.T) {
	bars, l := channel(bar(1, 120, 132, 119, 125), bar(2, 125, 126, 108, 112), bar(3, 112, 140, 111, 139))
	got := replay(Rules[0], long(), bars, l, 139, 0)
	// Sold at 130, bought back at 110 (+20), sold again at 130 while the price went to 139 (-9).
	if len(got.Fills) != 3 || !got.Fills[1].Buy {
		t.Fatalf("fills %+v", got.Fills)
	}
	near(t, got.Diff, 11)
	// The third candle closes above the edge, a breakout: no second sale.
	got = replay(Rules[1], long(), bars, l, 139, 0)
	if len(got.Fills) != 2 || got.Fills[0].Price != 125 || got.Fills[1].Price != 120 {
		t.Fatalf("fills %+v", got.Fills)
	}
	near(t, got.Diff, 5)
}

type feed struct {
	market.Feed
	bars []strategy.Bar
}

func (f feed) Fetch(context.Context, string) (market.Snapshot, error) {
	return market.Snapshot{Closed: f.bars, Last: 130}, nil
}

func TestRecordKeepsFinishedTrades(t *testing.T) {
	dir := t.TempDir()
	i := long()
	ideas := func() []monitor.Idea { return []monitor.Idea{i} }
	f := feed{bars: []strategy.Bar{bar(0, 100, 101, 99, 100), bar(1, 101, 161, 100, 150)}}
	tr, err := Open(dir, f, ideas, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.update(context.Background()); err != nil {
		t.Fatal(err)
	}
	i.Status, i.ResultPct, i.ClosedAt = monitor.StatusClosed, 20, t0.Add(2*span)
	if err := tr.update(context.Background()); err != nil {
		t.Fatal(err)
	}
	// After a restart a finished trade is left as written, whatever the candles say.
	again, err := Open(dir, feed{}, ideas, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := again.update(context.Background()); err != nil {
		t.Fatal(err)
	}
	x := again.rec.Trades[0]
	if len(again.rec.Trades) != 1 || !x.Closed {
		t.Fatalf("trades %+v", again.rec.Trades)
	}
	near(t, x.Hold, 40)
	near(t, x.Rules["6r"].Diff, 40) // half sold at 160 instead of 120
}
