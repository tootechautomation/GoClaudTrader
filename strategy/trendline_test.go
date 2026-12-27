package strategy

import "testing"

// falling builds candles with swing highs at 10 (110) and 25 (107): a line falling 0.2 a candle.
func falling(last float64) []Bar {
	bars := make([]Bar, 41)
	for i := range bars {
		bars[i] = Bar{Open: 100, High: 100.5, Low: 99.5, Close: 100}
	}
	bars[10].High, bars[25].High = 110, 107
	bars[40] = Bar{Open: 100, High: last + 0.5, Low: 99.5, Close: last}
	return bars
}

func TestFallingLineBreak(t *testing.T) {
	line, ok := FallingLine(falling(100))
	if !ok || line.At(40) != 104 {
		t.Fatalf("line = %+v, %v; want 104 at the last candle", line, ok)
	}
	if !BrokeFallingLine(falling(105), 0.1) {
		t.Error("a close above the line should count")
	}
	if BrokeFallingLine(falling(103), 0.1) {
		t.Error("a close below the line should not")
	}
	after := append(falling(105), Bar{Open: 105, High: 106, Low: 104, Close: 105})
	if BrokeFallingLine(after, 0.1) {
		t.Error("only the first close above the line counts")
	}
}

func TestTrendlineSignal(t *testing.T) {
	p := DefaultTrail()
	p.Trendline = true
	scan := ScanTrailBreakout(falling(105), p)
	if scan.Signal == nil || scan.Signal.Side != "long" {
		t.Fatalf("want a long signal, got %+v", scan)
	}
	if got := ScanTrailBreakout(falling(100), p).High; got <= 103.8 || got >= 104 {
		t.Errorf("next breakout level = %v; want the line one candle on, plus the buffer", got)
	}
}

func TestSupportLineMustHold(t *testing.T) {
	bars := falling(100)
	bars[10].Low, bars[25].Low = 90, 93 // a line rising 0.2 a candle, 96 at the last one
	if got, ok := SupportLine(bars); !ok || got.At(40) != 96 {
		t.Fatalf("support = %+v, %v; want 96 at the last candle", got, ok)
	}
	bars[35].Close = 94 // under the line, which is at 95 there
	if got, ok := SupportLine(bars); ok && got.At(35) > 94 {
		t.Errorf("a line that price closed under should be dropped, got %+v", got)
	}
}
