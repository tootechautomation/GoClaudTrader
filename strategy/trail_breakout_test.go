package strategy

import (
	"testing"
	"time"
)

func TestTrailSignalsOnlyOnANewHighClose(t *testing.T) {
	p := DefaultTrail()
	bars := flatBars(40, 100)
	if s := ScanTrailBreakout(bars, p); s.Signal != nil {
		t.Fatalf("flat market: %+v", s.Signal)
	}
	if s := ScanTrailBreakout(add(flatBars(40, 100), 100, 105, 99, 100.4, 100), p); s.Signal != nil {
		t.Error("a wick above the high is not a breakout")
	}
	s := ScanTrailBreakout(add(flatBars(40, 100), 100, 105, 99, 104, 100), p)
	if s.Signal == nil {
		t.Fatal("expected a signal")
	}
	if !(s.Signal.Stop < s.Signal.Limit && s.Signal.Limit < 104) {
		t.Errorf("levels out of order: %+v", s.Signal)
	}
	if got := (s.Signal.Limit - s.Signal.Stop) / s.ATR; got < 2.99 || got > 3.01 {
		t.Errorf("stop should be 3 ATR from the limit: %v", got)
	}
}

func TestTrailIsLongOnly(t *testing.T) {
	if s := ScanTrailBreakout(add(flatBars(40, 100), 100, 100, 90, 91, 100), DefaultTrail()); s.Signal != nil {
		t.Errorf("a breakdown must not signal: %+v", s.Signal)
	}
}

func TestTrailNeedsEnoughCandles(t *testing.T) {
	if s := ScanTrailBreakout(flatBars(5, 100), DefaultTrail()); s.Signal != nil || s.ATR != 0 {
		t.Errorf("%+v", s)
	}
}

func TestExitLevel(t *testing.T) {
	bars := []Bar{{High: 20, Low: 1}, {High: 12, Low: 8}, {High: 15, Low: 9}}
	if low, ok := ExitLevel(bars, 2, false); !ok || low != 8 {
		t.Errorf("long exit = %v, %v; want the lowest low of the last 2 candles, 8", low, ok)
	}
	if high, ok := ExitLevel(bars, 2, true); !ok || high != 15 {
		t.Errorf("short exit = %v, %v; want the highest high of the last 2 candles, 15", high, ok)
	}
	if _, ok := ExitLevel(bars, 4, false); ok {
		t.Error("want no level with too few candles")
	}
}

// flatBars is a quiet market: ATR is about 1.
func flatBars(n int, price float64) []Bar {
	out := make([]Bar, n)
	for i := range out {
		out[i] = Bar{Time: time.Unix(int64(i)*3600, 0), Open: price, High: price + 0.5, Low: price - 0.5, Close: price, Volume: 100}
	}
	return out
}

func add(bars []Bar, o, h, l, c, v float64) []Bar {
	t := bars[len(bars)-1].Time.Add(time.Hour)
	return append(bars, Bar{Time: t, Open: o, High: h, Low: l, Close: c, Volume: v})
}
