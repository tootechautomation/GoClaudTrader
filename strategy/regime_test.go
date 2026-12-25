package strategy

import (
	"math"
	"testing"
	"time"
)

// days builds 4h candles whose close changes by step each day.
func days(n int, start, step float64) []Bar {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var out []Bar
	for i := 0; i < n*6; i++ {
		p := start + step*float64(i/6)
		out = append(out, Bar{Time: t0.Add(time.Duration(i) * 4 * time.Hour), Open: p, High: p + 1, Low: p - 1, Close: p, Volume: 1})
	}
	return out
}

func TestRegime(t *testing.T) {
	if got := Regime(days(60, 100, 1), 50); got != "long" {
		t.Errorf("rising: %q", got)
	}
	if got := Regime(days(60, 200, -1), 50); got != "short" {
		t.Errorf("falling: %q", got)
	}
	if got := Regime(days(50, 100, 1), 50); got != "" { // the 50th day is still in progress
		t.Errorf("too little history: %q", got)
	}
	bars := days(60, 100, 1)
	bars[len(bars)-1].Close = 1 // today's price must not change the reading
	if got := Regime(bars, 50); got != "long" {
		t.Errorf("used an unfinished day: %q", got)
	}
}

func breakoutParams() TrailParams {
	p := DefaultTrail()
	p.MarketEntry, p.Shorts, p.RegimeDays = true, true, 50
	return p
}

func next(bars []Bar, c float64) []Bar {
	l := bars[len(bars)-1]
	return append(bars, Bar{Time: l.Time.Add(4 * time.Hour), Open: l.Close, High: math.Max(l.Close, c) + .1, Low: math.Min(l.Close, c) - .1, Close: c, Volume: 1})
}

func TestBreakoutFollowsTheLongerTrend(t *testing.T) {
	p := breakoutParams()
	down := days(60, 200, -.1)
	s := ScanTrailBreakout(next(down, 180), p)
	if s.Signal == nil || s.Signal.Side != "short" || s.Signal.Limit != 180 || s.Signal.Stop <= 180 {
		t.Fatalf("short: %+v", s)
	}
	if got := (s.Signal.Stop - 180) / s.ATR; math.Abs(got-3) > .01 {
		t.Errorf("stop is %v ATR away", got)
	}
	if s := ScanTrailBreakout(next(down, 220), p); s.Signal != nil || s.Skipped == "" {
		t.Errorf("a breakout against the trend should be skipped: %+v", s)
	}
	p.MinEfficiency = 1.1 // impossible, so everything counts as choppy
	if s := ScanTrailBreakout(next(down, 180), p); s.Signal != nil || s.Skipped == "" {
		t.Errorf("choppy: %+v", s)
	}
}

func TestDayLevels(t *testing.T) {
	t0 := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC) // a Tuesday
	var bars []Bar
	for i := 0; i < 96+40; i++ {
		bars = append(bars, Bar{Time: t0.Add(time.Duration(i) * 15 * time.Minute), Open: 100, High: 101, Low: 99, Close: 100})
	}
	bars[58].High, bars[59].Low = 105, 95 // 14:30 and 14:45 UTC: the New York open
	bars[60].High = 110                   // 15:00: after the opening range
	bars[100].High = 112                  // the next day breaks above and fails
	l := ComputeDayLevels(bars)
	if l.PrevHigh != 110 || l.PrevLow != 95 || l.OpenHigh != 105 || l.OpenLow != 95 {
		t.Errorf("%+v", l)
	}
	if l.Sweep != "break above yesterday's high failed" {
		t.Errorf("sweep = %q", l.Sweep)
	}
}

func TestHoldWeight(t *testing.T) {
	up, down := make([]float64, 130), make([]float64, 130)
	for i := range up {
		up[i], down[i] = 100*math.Pow(1.02, float64(i)), 100*math.Pow(.98, float64(i))
	}
	h, ok := HoldWeight(up, 6)
	vol := math.Log(1.02) * math.Sqrt(365)
	if !ok || h.Momentum != 1 || math.Abs(h.Weight-.3/vol*1.5/6) > 1e-9 {
		t.Errorf("up: %+v", h)
	}
	if h, _ := HoldWeight(down, 6); h.Weight != 0 {
		t.Errorf("down should hold nothing: %+v", h)
	}
	if _, ok := HoldWeight(up[:100], 6); ok {
		t.Error("too little history was accepted")
	}
}
