package bench

import (
	"math"
	"testing"

	"trendtraderv2025/m/v2/config"
)

// wave is a few hundred days of a rising price that swings, the same for every coin.
func wave() *Data {
	c := Coin{}
	for i := range 300 * 96 {
		t := From.Unix() + int64(i)*900
		price := 100 + float64(i)*0.002 + 4*math.Sin(float64(i)/300)
		c.Bars = append(c.Bars, Bar{T: t, O: price, H: price + 0.3, L: price - 0.3, C: price + 0.05, V: 10, B: 5})
	}
	d := &Data{coins: map[string]Coin{}, greed: map[int64]float64{}}
	for _, g := range Groups {
		for _, n := range g.Coins {
			d.coins[n] = c
		}
	}
	return d
}

func TestRunsTheEngineAndRepeatsItself(t *testing.T) {
	cfg := config.MonitorConfig{Source: "weex", Judge: true}.WithDefaults()
	cfg.Account = config.AccountConfig{Equity: 10000, RiskPct: 0.75, MaxLeverage: 1, MaxOpenTrades: 6, CapPerSlot: true}
	cfg.Pullback.RepriceMinutes = 60
	d := wave()
	first := Run(d, Options{Monitor: cfg})
	if first[0][0].Trades == 0 || first[1][0].Trades == 0 {
		t.Fatalf("want trades: %+v", first)
	}
	if again := Run(d, Options{Monitor: cfg}); again != first {
		t.Fatalf("want the same result each run:\n%+v\n%+v", first, again)
	}
	if pass, why := Verdict(first, first); !pass {
		t.Fatalf("a result matches itself: %v", why)
	}
	worse := first
	worse[0][1].Profit -= 100
	if pass, _ := Verdict(first, worse); pass {
		t.Fatal("less profit must not pass")
	}
}
