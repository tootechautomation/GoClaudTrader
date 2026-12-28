package strength

import (
	"math"
	"testing"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

func TestHoldsStrongAgainstWeakAndTurnsOneSliceADay(t *testing.T) {
	now := time.Date(2026, 6, 10, 0, 5, 0, 0, time.UTC)
	b, err := Open(t.TempDir(), Settings{Coins: []string{"A", "B", "C", "D"}, LookbackDays: 14, Each: 1, Dollars: 1400, CostPct: 0}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b.now = func() time.Time { return now }
	start := now.Truncate(day).Add(-30 * day)
	// A climbs fastest and D falls.
	for sym, step := range map[string]float64{"A": 0.3, "B": 0.1, "C": 0, "D": -0.2} {
		for i := range 31 * 6 {
			c := 100 + step*float64(i)
			b.bars[sym] = append(b.bars[sym], strategy.Bar{Time: start.Add(time.Duration(i) * bar), Close: c})
		}
		b.price[sym] = 100
	}
	note, err := b.update()
	if err != nil || note == "" {
		t.Fatalf("want the book filled: %q %v", note, err)
	}
	net := b.net()
	if math.Abs(net["A"]-700) > 1e-9 || math.Abs(net["D"]+700) > 1e-9 || net["B"] != 0 || net["C"] != 0 {
		t.Fatalf("want $700 long A and short D: %v", net)
	}
	if note, _ = b.update(); note != "" {
		t.Fatalf("nothing is due twice in a day: %q", note)
	}
	// Next day one slice turns over; the choice is the same, so nothing is traded.
	now = now.Add(day)
	b.price["A"] = 110
	if note, err = b.update(); err != nil || note != "" {
		t.Fatalf("want no trades for an unchanged choice: %q %v", note, err)
	}
	if got := b.open(); math.Abs(got-70) > 1e-9 {
		t.Fatalf("want +$70 open on a 10%% rise in $700, got %v", got)
	}
}

func TestEachSliceHasItsOwnDay(t *testing.T) {
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	seen := map[time.Time]bool{}
	for s := range slicesN {
		d := due(s, now)
		if d.After(now) || now.Sub(d) >= slicesN*day {
			t.Fatalf("slice %d due %v", s, d)
		}
		seen[d] = true
	}
	if len(seen) != slicesN {
		t.Fatalf("want seven different days, got %d", len(seen))
	}
}
