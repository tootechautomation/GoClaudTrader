package strategy

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"trendtraderv2025/m/v2/config"
)

type cachedDayBar struct {
	Open, High, Low, Close, Volume float64
}

func loadCachedDay(t *testing.T, path string) []Bar {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var in []cachedDayBar
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	out := make([]Bar, len(in))
	for i, b := range in {
		out[i] = Bar{Time: time.Unix(int64(i)*60, 0).UTC(), Open: b.Open, High: b.High, Low: b.Low, Close: b.Close, Volume: b.Volume}
	}
	return out
}

// TestReverseAtTrendUnchanged compares the backtest strategy against results
// recorded before Decide was extracted from it, on real cached SOXL candles, with
// Safety off and on. A failure means the strategy's trades changed.
func TestReverseAtTrendUnchanged(t *testing.T) {
	files, _ := filepath.Glob("../data/SOXL/SOXL_2025-*.json")
	if len(files) == 0 {
		t.Skip("cached SOXL data not available")
	}
	want, err := os.ReadFile("testdata/reverse_trend_baseline.txt")
	if err != nil {
		t.Fatal(err)
	}
	p := Params{Horizon: 5, RegLookback: 30, ATRPeriod: 14, EMAFast: 10, EMASlow: 34, ClampATR: 2, PivotLeft: 3, PivotRight: 2, BandTouchATR: 0.55, SlippagePerShare: 0.01, Units: 1300, MidlineFlipConfidence: 0.6}

	conf := config.GetConfig()
	saved := *conf
	defer func() { *conf = saved }()
	conf.ReplayDebug = false
	conf.Safety = config.SafetyConfig{
		LossLimit: -250, TrailingStopPct: 0.5, RiskPerTrade: 250, EnableATRStop: true, EnableTrail: true,
		ATRStopMult: 3.2, StopCloseOnly: true, ReentryCoolDownBars: 2, TrailStartR: 1.8, TrailGivebackR: 0.75,
		ScaleOutAtAdverseR: 1, MaxDailyLoss: -250, EquityTrail: 400, ConsecutiveStopCloses: 2,
	}

	var got strings.Builder
	for _, safety := range []bool{false, true} {
		conf.Safety.Enabled = safety
		for i, f := range files {
			if i%4 != 0 {
				continue
			}
			pnl, trades := ReverseAtTrend(loadCachedDay(t, f), p)
			sum := 0.0
			for j, tr := range trades {
				sum += float64(j+1) * (tr.Entry + 3*tr.Exit + 7*tr.PnL)
			}
			fmt.Fprintf(&got, "%v %s %.4f %d %.4f\n", safety, filepath.Base(f), pnl, len(trades), sum)
		}
	}
	if got.String() != string(want) {
		t.Errorf("strategy results differ from the recorded baseline\ngot:\n%s", got.String())
	}
}

func TestPlanLevels(t *testing.T) {
	tests := []struct {
		name                string
		side                string
		entry, dist, up, lo float64
		wantStop, wantTgt   float64
		wantRR              float64
	}{
		{"long uses channel", "long", 100, 2, 106, 90, 98, 106, 3},
		{"long floored at min", "long", 100, 2, 101, 90, 98, 103, 1.5},
		{"long capped at max", "long", 100, 2, 200, 90, 98, 108, 4},
		{"short uses channel", "short", 100, 2, 110, 94, 102, 94, 3},
		{"short floored at min", "short", 100, 2, 110, 99, 102, 97, 1.5},
		{"short capped at max", "short", 100, 2, 110, 1, 102, 92, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, ok := PlanLevels(tt.side, tt.entry, tt.dist, tt.up, tt.lo, 1.5, 4)
			if !ok {
				t.Fatal("expected levels")
			}
			if l.Stop != tt.wantStop || l.Target != tt.wantTgt || l.RiskReward != tt.wantRR {
				t.Errorf("got %+v", l)
			}
		})
	}
	if _, ok := PlanLevels("long", 100, 0, 110, 90, 1.5, 4); ok {
		t.Error("zero stop distance must be rejected")
	}
	if _, ok := PlanLevels("long", 100, 150, 110, 90, 1.5, 4); ok {
		t.Error("a negative stop price must be rejected")
	}
}
