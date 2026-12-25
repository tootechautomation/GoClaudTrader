package backtest

import (
	"testing"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

func TestContiguousAndCombineWhole(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 3, 0, 0, time.UTC)
	var bars []strategy.Bar
	for i := 0; i < 20; i++ { // 00:03 to 00:22, with 00:13 missing
		if i == 10 {
			continue
		}
		p := float64(i + 1)
		bars = append(bars, strategy.Bar{Time: start.Add(time.Duration(i) * time.Minute), Open: p, High: p + 1, Low: p - 1, Close: p, Volume: 1})
	}
	segs := Contiguous(bars, time.Minute)
	if len(segs) != 2 || len(segs[0]) != 10 || len(segs[1]) != 9 {
		t.Fatalf("segments: %d", len(segs))
	}
	a := CombineWhole(segs[0], time.Minute, 5*time.Minute) // only 00:05 is whole
	if len(a) != 1 || a[0].Open != 3 || a[0].Close != 7 || a[0].High != 8 || a[0].Low != 2 || a[0].Volume != 5 {
		t.Errorf("first segment: %+v", a)
	}
	if b := CombineWhole(segs[1], time.Minute, 5*time.Minute); len(b) != 1 || b[0].Time.Minute() != 15 {
		t.Errorf("second segment: %+v", b)
	}
	if Contiguous(nil, time.Minute) != nil {
		t.Error("no candles should give no segments")
	}
}
