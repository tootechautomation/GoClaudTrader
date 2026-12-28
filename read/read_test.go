package read

import (
	"math"
	"testing"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

// quiet is n candles going nowhere: range 2 for most of them, 0.6 for the last 30.
func quiet(n int) []strategy.Bar {
	out := make([]strategy.Bar, n)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range out {
		wide := 1.0
		if i >= n-30 {
			wide = 0.3
		} else if i%24 < 12 {
			wide = 3
		}
		out[i] = strategy.Bar{Time: start.Add(time.Duration(i) * time.Hour), Open: 100, High: 100 + wide, Low: 100 - wide, Close: 100, Volume: 10}
	}
	return out
}

func find(reads []Read, name string, dir int) *Read {
	for i := range reads {
		if reads[i].Name == name && reads[i].Dir == dir {
			return &reads[i]
		}
	}
	return nil
}

func TestBaseThenBreakout(t *testing.T) {
	b := quiet(240)
	if _, r := Assess(b, math.NaN()); find(r, Base, 0) == nil {
		t.Fatalf("want a base: %+v", r)
	}
	last := &b[len(b)-1]
	last.High, last.Close, last.Volume = 101.5, 101.4, 30
	_, r := Assess(b, math.NaN())
	if x := find(r, Breakup, 1); x == nil || x.Stop >= 101.4 {
		t.Fatalf("want a breakout up: %+v", r)
	}
}

func TestSweepIsAFlushWhenOpenInterestFalls(t *testing.T) {
	b := quiet(240)
	last := &b[len(b)-1]
	last.Low, last.Volume = 95, 40 // under every prior low, and back
	_, r := Assess(b, math.NaN())
	if x := find(r, Sweep, 1); x == nil || x.Stop >= 95 {
		t.Fatalf("want a sweep: %+v", r)
	}
	if _, r = Assess(b, -3); find(r, Flush, 1) == nil {
		t.Fatalf("want a flush: %+v", r)
	}
}

func TestTooFewCandlesSayNothing(t *testing.T) {
	if _, r := Assess(quiet(Need-1), 0); r != nil {
		t.Fatalf("%+v", r)
	}
}
