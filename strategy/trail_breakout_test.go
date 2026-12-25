package strategy

import "testing"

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
