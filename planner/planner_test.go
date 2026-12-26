package planner

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"trendtraderv2025/m/v2/config"
)

var now = time.Date(2026, 3, 2, 1, 0, 0, 0, time.UTC)

func trend(step float64) []float64 {
	c := make([]float64, 150)
	p := 100.0
	for i := range c {
		p *= 1 + step + 0.01*float64(i%2*2-1)
		c[i] = p
	}
	return c
}

func tracker(t *testing.T, closes map[string][]float64, day time.Time) (*Tracker, *[]string) {
	tr := New(config.PlanConfig{Equity: 1000, DailySummary: true}, []string{"BTC/USD", "ETH/USD"}, t.TempDir(),
		func(_ context.Context, s string) ([]float64, time.Time, error) {
			if closes[s] == nil {
				return nil, time.Time{}, errors.New("no data")
			}
			return closes[s], day, nil
		})
	tr.now = func() time.Time { return now }
	sent := &[]string{}
	tr.Notify = func(s string) { *sent = append(*sent, s) }
	return tr, sent
}

func TestBuysUptrendOncePerDay(t *testing.T) {
	tr, sent := tracker(t, map[string][]float64{"BTC/USD": trend(.01), "ETH/USD": trend(-.01)}, now.AddDate(0, 0, -1))
	for range 2 {
		if _, err := tr.Check(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(*sent) != 1 || !strings.Contains((*sent)[0], "BUY BTC/USD") || strings.Contains((*sent)[0], "ETH/USD") {
		t.Fatalf("sent %q", *sent)
	}
	s, _ := tr.Load()
	if s.Cash < 0 || s.Units["BTC/USD"] <= 0 || s.Units["ETH/USD"] != 0 {
		t.Fatalf("state %+v", s)
	}
}

func TestNothingTradesOnMissingOrStaleData(t *testing.T) {
	for name, tc := range map[string]struct {
		eth []float64
		age int
	}{"missing": {nil, 1}, "stale": {trend(.01), 3}} {
		tr, sent := tracker(t, map[string][]float64{"BTC/USD": trend(.01), "ETH/USD": tc.eth}, now.AddDate(0, 0, -tc.age))
		if _, err := tr.Check(context.Background()); err == nil || len(*sent) != 0 {
			t.Errorf("%s: err %v, sent %q", name, err, *sent)
		}
		if s, _ := tr.Load(); s.LastDay != "" || s.Cash != 1000 {
			t.Errorf("%s: account changed: %+v", name, s)
		}
	}
}

func TestRebalanceSellsAndLossLimit(t *testing.T) {
	cfg := config.PlanConfig{}.WithDefaults()
	s := State{Cash: 0, Peak: 1000, Units: map[string]float64{"BTC/USD": 7}, Price: map[string]float64{"BTC/USD": 100, "ETH/USD": 10}}
	orders, stopped := Rebalance(&s, map[string]float64{"BTC/USD": 0, "ETH/USD": .5}, cfg)
	if !stopped || len(orders) != 1 || orders[0].Buy || len(s.Units) != 0 {
		t.Fatalf("stopped %v orders %+v", stopped, orders)
	}
	if want := 700 * (1 - cfg.FeePct/100); math.Abs(s.Cash-want) > 1e-9 {
		t.Fatalf("cash %v, want %v", s.Cash, want)
	}
}

func TestNeverBorrows(t *testing.T) {
	s := State{Cash: 1000, Peak: 1000, Units: map[string]float64{}, Price: map[string]float64{"A": 1, "B": 1}}
	Rebalance(&s, map[string]float64{"A": .8, "B": .8}, config.PlanConfig{}.WithDefaults())
	if s.Cash < -1e-9 {
		t.Fatalf("cash %v", s.Cash)
	}
}
