package strategy

import (
	"math"
	"path/filepath"
	"testing"
	"time"
)

func flatBars(n int, price float64) []Bar {
	out := make([]Bar, n)
	for i := range out {
		// Small alternating range: ATR is about 1 and there are no clean swing points.
		out[i] = Bar{Time: time.Unix(int64(i)*3600, 0), Open: price, High: price + 0.5, Low: price - 0.5, Close: price, Volume: 100}
	}
	return out
}

// A market with resistance at 110 from one clear swing high.
func setupBars() []Bar {
	bars := flatBars(40, 100)
	for i, h := range map[int]float64{25: 104, 26: 107, 27: 110, 28: 107, 29: 104} {
		bars[i].High = h
		bars[i].Close = h - 1
		bars[i].Open = h - 2
	}
	for i := 30; i < 40; i++ { // drift back up under the level
		bars[i] = Bar{Time: bars[i].Time, Open: 105, High: 106, Low: 104, Close: 105, Volume: 100}
	}
	return bars
}

func add(bars []Bar, o, h, l, c, v float64) []Bar {
	t := bars[len(bars)-1].Time.Add(time.Hour)
	return append(bars, Bar{Time: t, Open: o, High: h, Low: l, Close: c, Volume: v})
}

func testParams() BreakoutRetestParams {
	p := DefaultBreakoutRetest()
	p.PivotLeft, p.PivotRight = 2, 2
	return p
}

func TestBreakoutPostsACompleteLimitPlan(t *testing.T) {
	p := testParams()
	if s := ScanBreakoutRetest(setupBars(), p); s.Signal != nil {
		t.Fatalf("no breakout yet: %+v", s.Signal)
	}
	bars := add(setupBars(), 106, 114, 105.5, 113, 500)
	s := ScanBreakoutRetest(bars, p)
	if s.Signal == nil || s.Signal.Side != "long" || s.Signal.Level != 110 {
		t.Fatalf("expected a long plan at 110: %+v", s)
	}
	sig := s.Signal
	if !(sig.Levels.Stop < 110 && 110 < sig.Limit && sig.Limit < sig.Levels.Target) {
		t.Errorf("levels out of order: %+v", sig)
	}
	if sig.Limit >= 113 {
		t.Errorf("the limit must wait below the breakout close: %v", sig.Limit)
	}
	if got := (sig.Levels.Target - sig.Limit) / (sig.Limit - sig.Levels.Stop); math.Abs(got-sig.Levels.RiskReward) > 1e-9 {
		t.Errorf("R:R %v does not match levels (%v)", sig.Levels.RiskReward, got)
	}
	// The same level is not a breakout again on the next candle.
	bars = add(bars, 113, 115, 112, 114, 500)
	if s = ScanBreakoutRetest(bars, p); s.Signal != nil {
		t.Errorf("a level should only break once: %+v", s.Signal)
	}
}

func TestBreakoutRejections(t *testing.T) {
	p := testParams()
	t.Run("low volume", func(t *testing.T) {
		if s := ScanBreakoutRetest(add(setupBars(), 106, 114, 105.5, 113, 100), p); s.Signal != nil {
			t.Error("should need volume")
		}
	})
	t.Run("closes short of the margin", func(t *testing.T) {
		if s := ScanBreakoutRetest(add(setupBars(), 106, 114, 105.5, 110.01, 500), p); s.Signal != nil {
			t.Error("should need to clear the level")
		}
	})
	t.Run("wick only", func(t *testing.T) {
		if s := ScanBreakoutRetest(add(setupBars(), 106, 114, 105.5, 108, 500), p); s.Signal != nil {
			t.Error("a wick is not a breakout")
		}
	})
	t.Run("not enough data", func(t *testing.T) {
		if s := ScanBreakoutRetest(flatBars(5, 100), p); s.Signal != nil || s.ATR != 0 {
			t.Errorf("%+v", s)
		}
	})
}

func TestTargetRespectsNextLevel(t *testing.T) {
	p := testParams()
	// An older, higher swing just above the breakout leaves too little room.
	bars := setupBars()
	for i, h := range map[int]float64{10: 109, 11: 111.5, 12: 109} {
		bars[i].High = h
	}
	s := ScanBreakoutRetest(add(bars, 106, 111, 105.5, 110.6, 500), p)
	if s.Signal != nil {
		t.Fatalf("should skip with too little room: %+v", s.Signal)
	}
	if s.Skipped == "" {
		t.Error("should say why it skipped")
	}
}

func mirror(bars []Bar) []Bar {
	const pivot = 400.0
	out := make([]Bar, len(bars))
	for i, b := range bars {
		out[i] = Bar{Time: b.Time, Open: pivot - b.Open, High: pivot - b.Low, Low: pivot - b.High, Close: pivot - b.Close, Volume: b.Volume}
	}
	return out
}

func TestShortIsTheMirrorOfLong(t *testing.T) {
	p := testParams()
	bars := add(setupBars(), 106, 114, 105.5, 113, 500)
	long := ScanBreakoutRetest(bars, p)
	short := ScanBreakoutRetest(mirror(bars), p)
	if long.Signal == nil || short.Signal == nil || short.Signal.Side != "short" {
		t.Fatalf("long=%+v short=%+v", long.Signal, short.Signal)
	}
	if math.Abs(short.Signal.Levels.RiskReward-long.Signal.Levels.RiskReward) > 1e-9 ||
		math.Abs((400-short.Signal.Limit)-long.Signal.Limit) > 1e-9 ||
		math.Abs((400-short.Signal.Levels.Stop)-long.Signal.Levels.Stop) > 1e-9 {
		t.Errorf("not symmetrical: %+v vs %+v", short.Signal, long.Signal)
	}
}

// A breakout level must be knowable on the breakout candle: judging it with every
// candle to come must give the same answer as judging it with only what had closed.
func TestBreakoutLevelUsesNoFutureCandles(t *testing.T) {
	p := DefaultBreakoutRetest()
	p.MinVolumeRatio = 0
	bars := loadCachedHours(t)
	found := 0
	fullHighs, fullLows := swingPoints(bars, p.PivotLeft, p.PivotRight)
	for b := p.WarmupBars(); b < len(bars); b++ {
		prefix := bars[:b+1]
		liveHighs, liveLows := swingPoints(prefix, p.PivotLeft, p.PivotRight)
		for _, c := range []struct {
			side       string
			full, live []swingPoint
		}{{"long", fullHighs, liveHighs}, {"short", fullLows, liveLows}} {
			lvlFull, okFull := brokenLevel(bars, c.full, b, c.side, p)
			lvlLive, okLive := brokenLevel(prefix, c.live, b, c.side, p)
			if okFull != okLive || lvlFull != lvlLive {
				t.Fatalf("bar %d %s: with future %v %v, without %v %v", b, c.side, lvlFull, okFull, lvlLive, okLive)
			}
			if okLive {
				found++
			}
		}
	}
	if found == 0 {
		t.Fatal("test data produced no breakouts, so this proved nothing")
	}
}

func loadCachedHours(t *testing.T) []Bar {
	t.Helper()
	files, _ := filepath.Glob("../data/SOXL/SOXL_2025-0[3-5]*.json")
	if len(files) == 0 {
		t.Skip("cached SOXL data not available")
	}
	var out []Bar
	for _, f := range files {
		bars := loadCachedDay(t, f)
		for i := 0; i+30 <= len(bars); i += 30 {
			c := Bar{Time: time.Unix(int64(len(out))*3600, 0), Open: bars[i].Open, High: bars[i].High, Low: bars[i].Low}
			for _, b := range bars[i : i+30] {
				c.High, c.Low, c.Close = math.Max(c.High, b.High), math.Min(c.Low, b.Low), b.Close
				c.Volume += b.Volume
			}
			out = append(out, c)
		}
	}
	return out
}
