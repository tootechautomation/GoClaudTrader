package monitor

import (
	"testing"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/strategy"
)

// rising is n 4h candles climbing by 1, so the bigger trend is up and the 5-candle average
// sits 2 under the last close.
func rising(n int) []strategy.Bar {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	out := make([]strategy.Bar, n)
	for i := range out {
		c := 100 + float64(i)
		out[i] = strategy.Bar{Time: start.Add(time.Duration(i) * 4 * time.Hour), Open: c - 1, High: c + 0.5, Low: c - 1.5, Close: c}
	}
	return out
}

func pullbackEngine() *Engine {
	p := strategy.DefaultTrail()
	p.PullbackAverage, p.StopATR, p.TrendAverage = 5, 1, 50
	id := 0
	return NewEngine(EngineConfig{Symbol: "BTC/USD", Strategy: StrategyPullback, Interval: 4 * time.Hour,
		Trail: &p, Limit: &LimitRules{FillBufferPct: 0.02}, NextID: func() int { id++; return id }}, nil)
}

func nextCandle(bars []strategy.Bar, high, low, close float64) strategy.Bar {
	last := bars[len(bars)-1]
	return strategy.Bar{Time: last.Time.Add(4 * time.Hour), Open: last.Close, High: high, Low: low, Close: close}
}

func TestPullbackOrderWaitsMovesAndFills(t *testing.T) {
	bars := rising(260)
	e := pullbackEngine()
	e.Update(market.Snapshot{Closed: bars[:259]})
	evs := e.Update(market.Snapshot{Closed: bars[259:]})
	if len(evs) != 1 || evs[0].Type != EventOpen || evs[0].Idea.Status != StatusPending || evs[0].Idea.Limit != 357 {
		t.Fatalf("want a buy waiting at the average, 357: %+v", evs)
	}
	// Price holds above it: the same order moves up with the average.
	up := nextCandle(bars, 360.5, 358.5, 360)
	evs = e.Update(market.Snapshot{Closed: []strategy.Bar{up}})
	if len(evs) != 1 || evs[0].Type != EventMove || evs[0].Idea.ID != 1 || evs[0].Idea.Limit != 358 {
		t.Fatalf("want order 1 moved to 358: %+v", evs)
	}
	down := nextCandle(append(bars, up), 360, 357.5, 358.5)
	evs = e.Update(market.Snapshot{Closed: []strategy.Bar{down}})
	if len(evs) == 0 || evs[0].Type != EventFill || evs[0].Idea.Entry != 358 || !evs[0].Idea.Trailing() {
		t.Fatalf("want a fill at 358 with a trailing stop: %+v", evs)
	}
}

func TestPullbackPostedAtStartIgnoresWhatAlreadyTraded(t *testing.T) {
	bars := rising(260)
	forming := nextCandle(bars, 359.5, 350, 359) // it dipped before the app started
	e := pullbackEngine()
	evs := e.Update(market.Snapshot{Closed: bars, Forming: &forming})
	if len(evs) != 1 || evs[0].Type != EventOpen || evs[0].Idea.Status != StatusPending {
		t.Fatalf("want a waiting order and no fill from the earlier dip: %+v", evs)
	}
	forming.Close = 356 // and now price really comes down to it
	evs = e.Update(market.Snapshot{Forming: &forming})
	if len(evs) != 1 || evs[0].Type != EventFill {
		t.Fatalf("want a fill from the price now: %+v", evs)
	}
}

func TestPullbackOrderIsReworkedHourly(t *testing.T) {
	bars := rising(260)
	e := pullbackEngine()
	var now time.Time
	e.cfg.Reprice, e.cfg.Now = time.Hour, func() time.Time { return now }
	forming := nextCandle(bars, 366, 358, 359.5)
	now = forming.Time.Add(10 * time.Minute)
	e.Update(market.Snapshot{Closed: bars[:259]})
	e.Update(market.Snapshot{Closed: bars[259:], Forming: &forming}) // a buy at 357
	// An hour on, price has run up: the buy follows it, to (356+357+358+359+364)/5.
	now = forming.Time.Add(time.Hour)
	forming.Close = 364
	evs := e.Update(market.Snapshot{Forming: &forming})
	if len(evs) != 1 || evs[0].Type != EventMove || evs[0].Idea.Limit != 358.8 {
		t.Fatalf("want the buy moved to 358.8: %+v", evs)
	}
	// The candle's low of 358 was before the move, so it doesn't fill the order.
	now = now.Add(time.Minute)
	if evs = e.Update(market.Snapshot{Forming: &forming}); len(evs) != 0 {
		t.Fatalf("want no fill from the earlier low: %+v", evs)
	}
	// A new low through the level does, even if price is back above it when seen.
	forming.Low, forming.Close = 357.9, 362
	evs = e.Update(market.Snapshot{Forming: &forming})
	if len(evs) != 1 || evs[0].Type != EventFill || evs[0].Idea.Entry != 358.8 {
		t.Fatalf("want a fill at 358.8: %+v", evs)
	}
}
