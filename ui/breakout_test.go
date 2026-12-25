package ui

import (
	"strings"
	"testing"

	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/strategy"
)

func TestBreakoutStatusWarnsAhead(t *testing.T) {
	s := monitor.SymbolView{Strategy: monitor.StrategyTrail, BreakLow: 100, Eval: strategy.Evaluation{ATR: 10}}
	for last, want := range map[float64]string{150: "short below 100.00, 5.0 ATR away", 105: "GET READY", 99: "BREAKING"} {
		s.Last = last
		if got := ansiRE.ReplaceAllString(breakoutStatus(s), ""); !strings.Contains(got, want) {
			t.Errorf("at %v: %q", last, got)
		}
	}
	s = monitor.SymbolView{Last: 150, BreakHigh: 155, Eval: strategy.Evaluation{ATR: 10}}
	if got := ansiRE.ReplaceAllString(breakoutStatus(s), ""); !strings.Contains(got, "GET READY  long above 155.00") {
		t.Errorf("long: %q", got)
	}
}

func TestAlignmentLine(t *testing.T) {
	v := monitor.View{Symbols: []monitor.SymbolView{{Symbol: "BTC/USD", Timeframe: "4h"}}, Readings: map[string]map[string]strategy.Reading{
		"BTC/USD": {"4h": {Trend: "short", RSI: 40, MACD: "short"}, "5m": {Trend: "short", RSI: 45, MACD: "long"}}}}
	line := ansiRE.ReplaceAllString(alignmentLine(v, State{})[0], "")
	if !strings.Contains(line, "4h ▼ RSI 40 MACD - · 5m ▼ RSI 45 MACD +") || !strings.Contains(line, "all down") {
		t.Error(line)
	}
	if alignmentLine(monitor.View{}, State{}) != nil {
		t.Error("nothing to show without readings")
	}
}
