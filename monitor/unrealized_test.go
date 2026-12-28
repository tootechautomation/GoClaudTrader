package monitor

import (
	"math"
	"testing"

	"trendtraderv2025/m/v2/config"
)

func TestUnrealized(t *testing.T) {
	long := Idea{Status: StatusOpen, Side: "long", Entry: 100, Limit: 100, Notional: 1000}
	short := Idea{Status: StatusOpen, Side: "short", Entry: 50, Limit: 50, Notional: 500}
	waiting := Idea{Status: StatusPending, Side: "long", Entry: 10, Limit: 10, Notional: 800}
	v := View{Fees: config.FeeConfig{MakerPct: 0.02, TakerPct: 0.05, SlippagePct: 0.03}, Symbols: []SymbolView{
		{Last: 102, Open: &long},   // +2%: $20
		{Last: 51, Open: &short},   // -2%: -$10
		{Last: 12, Open: &waiting}, // not filled
		{Open: &long},              // no price yet
	}}
	u := v.Unrealized()
	// Costs are 0.02 in and 0.08 out, so 0.1% of $1500.
	if u.Positions != 3 || u.Unpriced != 1 || math.Abs(u.Gross-10) > 1e-9 || math.Abs(u.Net-8.5) > 1e-9 {
		t.Errorf("%+v", u)
	}
}
